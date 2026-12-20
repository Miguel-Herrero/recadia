package valkey_test

import (
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/testinfra"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/valkey"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

var (
	now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	sol = domain.Point{Lat: 40.416775, Lng: -3.703790}
)

func newStore(t *testing.T) *valkey.Positions {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: testinfra.Redis(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	return valkey.NewPositions(rdb)
}

// near returns a point about dm metres north of sol.
func near(dm float64) domain.Point { return domain.Point{Lat: sol.Lat + dm/111_320, Lng: sol.Lng} }

func save(t *testing.T, s *valkey.Positions, courier string, p domain.Point, sent, received time.Time) bool {
	t.Helper()
	ok, err := s.Save(context.Background(), domain.Position{Courier: domain.CourierID(courier), Point: p, SentAt: sent, ReceivedAt: received})
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestOlderPositionNeverReplacesNewer(t *testing.T) {
	s := newStore(t)
	if !save(t, s, "c1", near(100), now, now) {
		t.Fatal("first position not stored")
	}
	if save(t, s, "c1", near(900), now.Add(-time.Second), now.Add(time.Second)) {
		t.Error("an older position replaced a newer one")
	}
	if save(t, s, "c1", near(900), now, now.Add(time.Second)) {
		t.Error("a position sent at the same time replaced the stored one")
	}
	got, err := s.Near(context.Background(), domain.Search{Center: sol, RadiusM: 2000, Limit: 10}, now.Add(-time.Minute))
	if err != nil || len(got) != 1 || got[0].DistanceM > 150 {
		t.Fatalf("near = %+v, %v: want c1 at about 100 m", got, err)
	}
}

func TestNearIsNearestFirstFreshOnlyAndStaleDoesNotTakeTheLimit(t *testing.T) {
	s := newStore(t)
	save(t, s, "stale-closest", near(10), now.Add(-time.Minute), now.Add(-time.Minute))
	save(t, s, "far", near(800), now, now)
	save(t, s, "mid", near(300), now, now)
	save(t, s, "outside", near(3000), now, now)
	got, err := s.Near(context.Background(), domain.Search{Center: sol, RadiusM: 1000, Limit: 2}, now.Add(-30*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Courier != "mid" || got[1].Courier != "far" {
		t.Fatalf("near = %+v, want mid then far", got)
	}
	if !got[0].SentAt.Equal(now) || got[0].DistanceM < 250 || got[0].DistanceM > 350 {
		t.Errorf("mid = %+v", got[0])
	}
}

func TestDeleteReceivedBeforeRemovesEveryTrace(t *testing.T) {
	s := newStore(t)
	save(t, s, "old", near(10), now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	save(t, s, "new", near(20), now, now)
	n, err := s.DeleteReceivedBefore(context.Background(), now.Add(-time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, %v: want 1", n, err)
	}
	got, _ := s.Near(context.Background(), domain.Search{Center: sol, RadiusM: 100, Limit: 10}, time.Time{})
	if len(got) != 1 || got[0].Courier != "new" {
		t.Errorf("near = %+v, want only new", got)
	}
	// Deleted means gone: a position sent earlier than the deleted one is accepted again.
	if !save(t, s, "old", near(10), now.Add(-3*time.Hour), now) {
		t.Error("the deleted courier's sent time was kept")
	}
}
