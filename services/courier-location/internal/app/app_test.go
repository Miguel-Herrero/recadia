package app_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type fakePositions struct {
	latest     map[domain.CourierID]domain.Position
	freshSince time.Time
	search     domain.Search
	deleted    time.Time
}

func (f *fakePositions) Save(_ context.Context, p domain.Position) (bool, error) {
	if cur, ok := f.latest[p.Courier]; ok && !cur.SentAt.Before(p.SentAt) {
		return false, nil
	}
	f.latest[p.Courier] = p
	return true, nil
}

func (f *fakePositions) Near(_ context.Context, s domain.Search, freshSince time.Time) ([]domain.Nearby, error) {
	f.search, f.freshSince = s, freshSince
	return nil, nil
}

func (f *fakePositions) DeleteReceivedBefore(_ context.Context, t time.Time) (int, error) {
	f.deleted = t
	return 0, nil
}

type fakePublisher struct {
	events []domain.Event
	err    error
}

func (f *fakePublisher) Publish(_ context.Context, e domain.Event) error {
	if f.err != nil {
		return f.err
	}
	f.events = append(f.events, e)
	return nil
}

type ids struct{}

func (ids) NewID() string { return "event-id" }

func newService(t *testing.T, pub *fakePublisher) (*app.Service, *fakePositions) {
	t.Helper()
	pos := &fakePositions{latest: map[domain.CourierID]domain.Position{}}
	svc, err := app.New(app.Deps{Positions: pos, Publisher: pub, IDs: ids{},
		Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	return svc, pos
}

func report(courier string, at time.Time) app.Report {
	return app.Report{CourierID: courier, Point: domain.Point{Lat: 40.4, Lng: -3.7}, At: at}
}

func TestReportStoresNewerAndCountsOlder(t *testing.T) {
	pub := &fakePublisher{}
	svc, _ := newService(t, pub)
	res, err := svc.ReportPositions(context.Background(), []app.Report{
		report("c1", now.Add(-2*time.Second)),
		report("c1", now.Add(-5*time.Second)), // older: never replaces
		report("c1", now.Add(-2*time.Second)), // same time: a retry
		report("c2", now),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stored != 2 || res.Stale != 2 {
		t.Errorf("result = %+v, want 2 stored and 2 stale", res)
	}
	if len(pub.events) != 2 || pub.events[0].Type != domain.PositionReportedType {
		t.Errorf("events = %+v, want one per stored position", pub.events)
	}
}

func TestReportRefusesTheWholeBatchIfOneIsInvalid(t *testing.T) {
	svc, pos := newService(t, &fakePublisher{})
	bad := report("c2", now)
	bad.Point.Lat = 91
	_, err := svc.ReportPositions(context.Background(), []app.Report{report("c1", now), bad})
	if !errors.Is(err, domain.ErrInvalid) || len(pos.latest) != 0 {
		t.Errorf("err = %v, stored = %d: want ErrInvalid and nothing stored", err, len(pos.latest))
	}
	if _, err := svc.ReportPositions(context.Background(), nil); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("an empty batch: err = %v", err)
	}
}

func TestReportKeepsThePositionWhenPublishingFails(t *testing.T) {
	svc, pos := newService(t, &fakePublisher{err: errors.New("bus down")})
	res, err := svc.ReportPositions(context.Background(), []app.Report{report("c1", now)})
	if err != nil || res.Stored != 1 || len(pos.latest) != 1 {
		t.Errorf("res = %+v, err = %v: the position must be stored and the request succeed", res, err)
	}
}

func TestCouriersNearAsksOnlyForFreshPositions(t *testing.T) {
	svc, pos := newService(t, &fakePublisher{})
	if _, err := svc.CouriersNear(context.Background(), domain.Search{Center: domain.Point{Lat: 40, Lng: -3}, RadiusM: 500}); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(-30 * time.Second); !pos.freshSince.Equal(want) {
		t.Errorf("freshSince = %s, want %s", pos.freshSince, want)
	}
	if pos.search.Limit != domain.DefaultLimit {
		t.Errorf("limit = %d, want the default", pos.search.Limit)
	}
	if _, err := svc.CouriersNear(context.Background(), domain.Search{Center: domain.Point{Lat: 100}, RadiusM: 500}); !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid center: err = %v", err)
	}
}

func TestJanitorDeletesEarlyEnoughToKeepNothingPastRetention(t *testing.T) {
	pos := &fakePositions{}
	j := &app.Janitor{Positions: pos, Retention: time.Hour, Interval: time.Minute,
		Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	j.Run(ctx)
	// The next sweep is a minute away, so it deletes what would pass the hour before then.
	if want := now.Add(-59 * time.Minute); !pos.deleted.Equal(want) {
		t.Errorf("deleted before %s, want %s", pos.deleted, want)
	}
}
