package redisstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/redisstore"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func newStore(t *testing.T) (*redisstore.Store, *redis.Client) {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: testinfra.Redis(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	return redisstore.New(rdb), rdb
}

func pos(id string, lat, lng float64, at time.Time) domain.Position {
	return domain.Position{CourierID: domain.CourierID(id), Point: domain.Point{Lat: lat, Lng: lng}, RecordedAt: at}
}

func TestOlderOrEqualPositionNeverReplacesTheStoredOne(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	applied, err := s.Put(ctx, []domain.Position{pos("c1", 40.4, -3.7, t0)}, t0)
	if err != nil || !applied[0] {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	applied, err = s.Put(ctx, []domain.Position{pos("c1", 41, -4, t0.Add(-time.Second)), pos("c1", 42, -5, t0)}, t0.Add(time.Second))
	if err != nil || applied[0] || applied[1] {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	got, err := s.Nearby(ctx, domain.Query{Center: domain.Point{Lat: 40.4, Lng: -3.7}, RadiusMeters: 100, Limit: 5}, t0.Add(-time.Minute))
	if err != nil || len(got) != 1 || got[0].CourierID != "c1" {
		t.Fatalf("got=%v err=%v", got, err)
	}
	if d := got[0].Point.Lat - 40.4; d > 1e-4 || d < -1e-4 {
		t.Fatalf("stored position was replaced: %+v", got[0])
	}
	// A newer one does replace it.
	applied, err = s.Put(ctx, []domain.Position{pos("c1", 40.4005, -3.7, t0.Add(time.Second))}, t0.Add(time.Second))
	if err != nil || !applied[0] {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
}

func TestNearbyIsNearestFirstWithinRadiusAndFresh(t *testing.T) {
	s, _ := newStore(t)
	ctx := context.Background()
	_, err := s.Put(ctx, []domain.Position{
		pos("third", 40.4180, -3.7038, t0), pos("first", 40.4170, -3.7038, t0), pos("second", 40.4175, -3.7038, t0),
		pos("outside", 40.5000, -3.7038, t0),
	}, t0)
	if err != nil {
		t.Fatal(err)
	}
	// Received a minute before the others: stale, whatever its recorded time.
	if _, err = s.Put(ctx, []domain.Position{pos("stale", 40.41701, -3.7038, t0)}, t0.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	// Recorded far in the past by a slow phone but received now: fresh.
	if _, err = s.Put(ctx, []domain.Position{pos("slow-phone", 40.41705, -3.7038, t0.Add(-5*time.Minute))}, t0); err != nil {
		t.Fatal(err)
	}
	q := domain.Query{Center: domain.Point{Lat: 40.4168, Lng: -3.7038}, RadiusMeters: 500, Limit: 10}
	got, err := s.Nearby(ctx, q, t0.Add(-30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, string(c.CourierID))
	}
	if len(ids) != 4 || ids[0] != "first" || ids[1] != "slow-phone" || ids[2] != "second" || ids[3] != "third" {
		t.Fatalf("ids=%v", ids)
	}
	if got[0].DistanceMeters <= 0 || got[0].DistanceMeters >= got[3].DistanceMeters {
		t.Fatalf("distances %v %v", got[0].DistanceMeters, got[3].DistanceMeters)
	}
	if !got[1].RecordedAt.Equal(t0.Add(-5 * time.Minute)) {
		t.Fatalf("recorded at must stay the phone's time: %v", got[1].RecordedAt)
	}
	if !got[0].RecordedAt.Equal(t0) {
		t.Fatalf("recorded at %v", got[0].RecordedAt)
	}
	q.Limit = 2
	if got, _ = s.Nearby(ctx, q, t0.Add(-30*time.Second)); len(got) != 2 || got[0].CourierID != "first" {
		t.Fatalf("limit: %v", got)
	}
}

func TestSweepDeletesPositionsWithNoReceiveTime(t *testing.T) {
	s, rdb := newStore(t)
	ctx := context.Background()
	// A position written the old way: geo and recorded-at only.
	rdb.GeoAdd(ctx, "{courier-location}:geo", &redis.GeoLocation{Name: "legacy", Longitude: -3.7, Latitude: 40.4})
	rdb.ZAdd(ctx, "{courier-location}:seen", redis.Z{Score: float64(t0.UnixMilli()), Member: "legacy"})
	if _, err := s.Put(ctx, []domain.Position{pos("fresh", 40.4, -3.7, t0)}, t0); err != nil {
		t.Fatal(err)
	}
	n, err := s.Sweep(ctx, t0.Add(-time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, k := range []string{"geo", "seen", "recv"} {
		if c := rdb.ZCard(ctx, "{courier-location}:"+k).Val(); c != 1 {
			t.Fatalf("%s holds %d, want 1 (only the fresh one)", k, c)
		}
	}
}

func TestSweepDeletesOldPositionsFromBothIndexes(t *testing.T) {
	s, rdb := newStore(t)
	ctx := context.Background()
	// "old" was received long ago by a phone whose clock claims it is new; "new" the reverse.
	if _, err := s.Put(ctx, []domain.Position{pos("old", 40.4, -3.7, t0.Add(time.Hour))}, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, []domain.Position{pos("new", 40.4, -3.7, t0.Add(-time.Hour))}, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	n, err := s.Sweep(ctx, t0.Add(30*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if c := rdb.ZCard(ctx, "{courier-location}:recv").Val(); c != 1 {
		t.Fatalf("recv index holds %d, want 1", c)
	}
	if c := rdb.ZCard(ctx, "{courier-location}:geo").Val(); c != 1 {
		t.Fatalf("geo index holds %d, want 1", c)
	}
	if c := rdb.ZCard(ctx, "{courier-location}:seen").Val(); c != 1 {
		t.Fatalf("seen index holds %d, want 1", c)
	}
	// After deletion an old position can be stored again (nothing remembers it).
	if applied, _ := s.Put(ctx, []domain.Position{pos("old", 40.4, -3.7, t0)}, t0); !applied[0] {
		t.Fatal("deleted position was still remembered")
	}
}
