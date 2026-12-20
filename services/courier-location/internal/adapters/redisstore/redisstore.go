// Package redisstore keeps the latest position of every courier in Redis: a
// geospatial index for radius queries and two sorted sets: one holds when the
// phone says each position was recorded (it decides which position is newer),
// the other when the service received it (it decides visibility and deletion).
// All three change in one script, so they never disagree.
package redisstore

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// The hash tag keeps both keys in one slot, which scripts need on a cluster.
const (
	geoKey  = "{courier-location}:geo"
	seenKey = "{courier-location}:seen" // the phone's clock: recorded at
	recvKey = "{courier-location}:recv" // the service's clock: received at
)

// ARGV: received at in ms, then n groups of (courier id, recorded at in ms, lng,
// lat). Returns 1 per group that became the courier's latest position, 0 per one
// that was not newer. Only the phone's time decides which is newer.
var putScript = redis.NewScript(`
local out = {}
for i = 2, #ARGV, 4 do
  local cur = redis.call('ZSCORE', KEYS[2], ARGV[i])
  if cur and tonumber(cur) >= tonumber(ARGV[i + 1]) then
    out[#out + 1] = 0
  else
    redis.call('GEOADD', KEYS[1], ARGV[i + 2], ARGV[i + 3], ARGV[i])
    redis.call('ZADD', KEYS[2], ARGV[i + 1], ARGV[i])
    redis.call('ZADD', KEYS[3], ARGV[1], ARGV[i])
    out[#out + 1] = 1
  end
end
return out
`)

// ARGV: lng, lat, radius in meters, oldest received-at in ms, limit.
// Returns {id, distance, lng, lat, recorded at ms} nearest first.
var nearbyScript = redis.NewScript(`
local found = redis.call('GEOSEARCH', KEYS[1], 'FROMLONLAT', ARGV[1], ARGV[2], 'BYRADIUS', ARGV[3], 'm', 'ASC', 'WITHDIST', 'WITHCOORD')
local out = {}
local limit = tonumber(ARGV[5])
for _, f in ipairs(found) do
  local recv = redis.call('ZSCORE', KEYS[3], f[1])
  if recv and tonumber(recv) >= tonumber(ARGV[4]) then
    out[#out + 1] = {f[1], f[2], f[3][1], f[3][2], redis.call('ZSCORE', KEYS[2], f[1])}
    if #out >= limit then break end
  end
end
return out
`)

// ARGV: cutoff in ms. Removes up to 1000 positions and returns how many: first
// those received before the cutoff, then those with no receive time at all
// (written before the receive-time index existed, so their age is unknown and
// the one hour limit must still hold for them).
var sweepScript = redis.NewScript(`
local ids = redis.call('ZRANGEBYSCORE', KEYS[3], '-inf', '(' .. ARGV[1], 'LIMIT', 0, 1000)
if #ids == 0 then
  local orphans = redis.call('ZDIFF', 2, KEYS[2], KEYS[3])
  for i = 1, math.min(#orphans, 1000) do ids[i] = orphans[i] end
end
if #ids > 0 then
  redis.call('ZREM', KEYS[1], unpack(ids))
  redis.call('ZREM', KEYS[2], unpack(ids))
  redis.call('ZREM', KEYS[3], unpack(ids))
end
return #ids
`)

const sweepBatch = 1000

// Store implements ports.PositionStore.
type Store struct{ rdb redis.Scripter }

// New returns a Store over a Redis client.
func New(rdb redis.Scripter) *Store { return &Store{rdb: rdb} }

func keys() []string { return []string{geoKey, seenKey, recvKey} }

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// Put implements ports.PositionStore.
func (s *Store) Put(ctx context.Context, positions []domain.Position, receivedAt time.Time) ([]bool, error) {
	args := make([]any, 0, 1+4*len(positions))
	args = append(args, receivedAt.UnixMilli())
	for _, p := range positions {
		args = append(args, string(p.CourierID), p.RecordedAt.UnixMilli(), num(p.Point.Lng), num(p.Point.Lat))
	}
	raw, err := putScript.Run(ctx, s.rdb, keys(), args...).Slice()
	if err != nil {
		return nil, fmt.Errorf("put positions: %w", err)
	}
	if len(raw) != len(positions) {
		return nil, fmt.Errorf("put positions: got %d results for %d positions", len(raw), len(positions))
	}
	applied := make([]bool, len(raw))
	for i, v := range raw {
		applied[i] = v == int64(1)
	}
	return applied, nil
}

// Nearby implements ports.PositionStore.
func (s *Store) Nearby(ctx context.Context, q domain.Query, newerThan time.Time) ([]domain.Nearby, error) {
	raw, err := nearbyScript.Run(ctx, s.rdb, keys(), num(q.Center.Lng), num(q.Center.Lat), num(q.RadiusMeters), newerThan.UnixMilli(), q.Limit).Slice()
	if err != nil {
		return nil, fmt.Errorf("nearby: %w", err)
	}
	out := make([]domain.Nearby, 0, len(raw))
	for _, r := range raw {
		row, ok := r.([]any)
		if !ok || len(row) != 5 {
			return nil, fmt.Errorf("nearby: unexpected row %v", r)
		}
		n, err := parseRow(row)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func parseRow(row []any) (domain.Nearby, error) {
	f := make([]float64, 4)
	for i, v := range row[1:] {
		s, ok := v.(string)
		if !ok {
			return domain.Nearby{}, fmt.Errorf("nearby: unexpected value in row")
		}
		x, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return domain.Nearby{}, fmt.Errorf("nearby: %w", err)
		}
		f[i] = x
	}
	id, _ := row[0].(string)
	return domain.Nearby{
		Position:       domain.Position{CourierID: domain.CourierID(id), Point: domain.Point{Lat: f[2], Lng: f[1]}, RecordedAt: time.UnixMilli(int64(f[3])).UTC()},
		DistanceMeters: f[0],
	}, nil
}

// Sweep deletes every position received before cutoff and returns how many.
func (s *Store) Sweep(ctx context.Context, cutoff time.Time) (int, error) {
	total := 0
	for {
		n, err := sweepScript.Run(ctx, s.rdb, keys(), cutoff.UnixMilli()).Int()
		if err != nil {
			return total, fmt.Errorf("sweep: %w", err)
		}
		total += n
		if n < sweepBatch {
			return total, nil
		}
	}
}

// RunSweeper deletes positions older than retention every interval until ctx
// ends. A position therefore lives at most retention + interval after it was
// received, whatever its recorded time says. It logs counts, never positions.
func (s *Store) RunSweeper(ctx context.Context, retention, interval time.Duration, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := s.Sweep(ctx, time.Now().Add(-retention))
			if err != nil {
				log.ErrorContext(ctx, "sweep expired positions", "error", err)
				continue
			}
			if n > 0 {
				log.InfoContext(ctx, "expired positions deleted", "count", n)
			}
		}
	}
}
