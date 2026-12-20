// Package valkey keeps couriers' latest positions in Valkey: a geo set for
// "who is near", and two sorted sets with each courier's sent and received
// times, for ordering and for freshness and retention.
package valkey

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

// Keys share a hash tag, so a cluster would keep them on one shard.
const (
	keyGeo      = "{courier-location}:geo"
	keySent     = "{courier-location}:sent"
	keyReceived = "{courier-location}:received"
)

// save replaces a courier's position only if it was sent later than the one
// stored. One script, so two positions of the same courier cannot interleave.
var save = redis.NewScript(`
local current = redis.call('ZSCORE', KEYS[2], ARGV[1])
if current and tonumber(current) >= tonumber(ARGV[4]) then return 0 end
redis.call('GEOADD', KEYS[1], ARGV[2], ARGV[3], ARGV[1])
redis.call('ZADD', KEYS[2], ARGV[4], ARGV[1])
redis.call('ZADD', KEYS[3], ARGV[5], ARGV[1])
return 1`)

// expire deletes up to ARGV[2] couriers received before ARGV[1] from every set.
var expire = redis.NewScript(`
local ids = redis.call('ZRANGE', KEYS[3], '-inf', '(' .. ARGV[1], 'BYSCORE', 'LIMIT', 0, tonumber(ARGV[2]))
if #ids == 0 then return 0 end
redis.call('ZREM', KEYS[1], unpack(ids))
redis.call('ZREM', KEYS[2], unpack(ids))
redis.call('ZREM', KEYS[3], unpack(ids))
return #ids`)

const expireBatch = 1000

// Positions implements ports.Positions.
type Positions struct{ rdb redis.UniversalClient }

// NewPositions returns Positions on rdb.
func NewPositions(rdb redis.UniversalClient) *Positions { return &Positions{rdb: rdb} }

// Save implements ports.Positions.
func (s *Positions) Save(ctx context.Context, p domain.Position) (bool, error) {
	n, err := save.Run(ctx, s.rdb, []string{keyGeo, keySent, keyReceived},
		string(p.Courier), p.Point.Lng, p.Point.Lat, p.SentAt.UnixMicro(), p.ReceivedAt.UnixMicro()).Int()
	if err != nil {
		return false, fmt.Errorf("save position: %w", err)
	}
	return n == 1, nil
}

// Near implements ports.Positions. The geo search runs unbounded within the
// radius, so stale couriers never push fresh ones out of the limit.
func (s *Positions) Near(ctx context.Context, q domain.Search, freshSince time.Time) ([]domain.Nearby, error) {
	locs, err := s.rdb.GeoSearchLocation(ctx, keyGeo, &redis.GeoSearchLocationQuery{
		GeoSearchQuery: redis.GeoSearchQuery{
			Longitude: q.Center.Lng, Latitude: q.Center.Lat,
			Radius: q.RadiusM, RadiusUnit: "m", Sort: "ASC",
		},
		WithCoord: true, WithDist: true,
	}).Result()
	if err != nil {
		return nil, fmt.Errorf("search positions: %w", err)
	}
	if len(locs) == 0 {
		return nil, nil
	}
	ids := make([]string, len(locs))
	for i, l := range locs {
		ids[i] = l.Name
	}
	pipe := s.rdb.Pipeline()
	sent := pipe.ZMScore(ctx, keySent, ids...)
	received := pipe.ZMScore(ctx, keyReceived, ids...)
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("read position times: %w", err)
	}
	fresh := freshSince.UnixMicro()
	out := make([]domain.Nearby, 0, min(len(locs), q.Limit))
	for i, l := range locs {
		r := received.Val()[i]
		if r == 0 || int64(r) < fresh {
			continue
		}
		out = append(out, domain.Nearby{
			Position: domain.Position{
				Courier:    domain.CourierID(l.Name),
				Point:      domain.Point{Lat: l.Latitude, Lng: l.Longitude},
				SentAt:     time.UnixMicro(int64(sent.Val()[i])).UTC(),
				ReceivedAt: time.UnixMicro(int64(r)).UTC(),
			},
			DistanceM: l.Dist,
		})
		if len(out) == q.Limit {
			break
		}
	}
	return out, nil
}

// DeleteReceivedBefore implements ports.Positions.
func (s *Positions) DeleteReceivedBefore(ctx context.Context, t time.Time) (int, error) {
	total := 0
	for {
		n, err := expire.Run(ctx, s.rdb, []string{keyGeo, keySent, keyReceived},
			strconv.FormatInt(t.UnixMicro(), 10), expireBatch).Int()
		if err != nil {
			return total, fmt.Errorf("delete expired positions: %w", err)
		}
		total += n
		if n < expireBatch {
			return total, nil
		}
	}
}
