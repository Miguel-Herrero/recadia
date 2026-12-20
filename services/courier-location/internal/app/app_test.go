package app_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/app"
	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

type fakeStore struct {
	latest   map[domain.CourierID]domain.Position
	received map[domain.CourierID]time.Time
	err      error
}

func (f *fakeStore) Put(_ context.Context, ps []domain.Position, receivedAt time.Time) ([]bool, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]bool, len(ps))
	for i, p := range ps {
		if cur, ok := f.latest[p.CourierID]; ok && !p.RecordedAt.After(cur.RecordedAt) {
			continue
		}
		f.latest[p.CourierID] = p
		f.received[p.CourierID] = receivedAt
		out[i] = true
	}
	return out, nil
}

func (f *fakeStore) Nearby(_ context.Context, q domain.Query, newerThan time.Time) ([]domain.Nearby, error) {
	var out []domain.Nearby
	for id, p := range f.latest {
		if f.received[id].Before(newerThan) {
			continue
		}
		// Distance in degrees is enough for a fake: only the order matters.
		d := (p.Point.Lat-q.Center.Lat)*(p.Point.Lat-q.Center.Lat) + (p.Point.Lng-q.Center.Lng)*(p.Point.Lng-q.Center.Lng)
		out = append(out, domain.Nearby{Position: p, DistanceMeters: d})
	}
	for i := range out { // insertion sort, nearest first
		for j := i; j > 0 && out[j].DistanceMeters < out[j-1].DistanceMeters; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if len(out) > q.Limit {
		out = out[:q.Limit]
	}
	return out, nil
}

type fakePublisher struct{ events []domain.Event }

func (f *fakePublisher) Publish(_ context.Context, e domain.Event) { f.events = append(f.events, e) }

type fakeMetrics struct{ accepted, stale int }

func (f *fakeMetrics) PositionsReceived(a, s int) { f.accepted += a; f.stale += s }
func (f *fakeMetrics) PositionAge(time.Duration)  {}

type rig struct {
	svc   *app.Service
	store *fakeStore
	pub   *fakePublisher
	m     *fakeMetrics
	logs  *bytes.Buffer
	now   time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{store: &fakeStore{latest: map[domain.CourierID]domain.Position{}, received: map[domain.CourierID]time.Time{}}, pub: &fakePublisher{}, m: &fakeMetrics{}, logs: &bytes.Buffer{}, now: t0}
	svc, err := app.New(app.Deps{
		Store: r.store, Publisher: r.pub, Metrics: r.m, Now: func() time.Time { return r.now },
		Log: slog.New(slog.NewJSONHandler(r.logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	r.svc = svc
	return r
}

func in(id string, lat, lng float64, at time.Time) app.PositionInput {
	return app.PositionInput{CourierID: domain.CourierID(id), Point: domain.Point{Lat: lat, Lng: lng}, RecordedAt: at}
}

func TestRecordStoresAndAnnouncesTheLatestPosition(t *testing.T) {
	r := newRig(t)
	res, err := r.svc.Record(context.Background(), []app.PositionInput{in("c1", 40.4, -3.7, t0), in("c2", 40.5, -3.6, t0)})
	if err != nil || res.Accepted != 2 || res.Stale != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if len(r.pub.events) != 2 || r.pub.events[0].Type != domain.EventType {
		t.Fatalf("events=%+v", r.pub.events)
	}
	if r.m.accepted != 2 {
		t.Fatalf("metrics=%+v", r.m)
	}
}

func TestAPositionOlderThanTheStoredOneNeverReplacesIt(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	if _, err := r.svc.Record(ctx, []app.PositionInput{in("c1", 40.4, -3.7, t0)}); err != nil {
		t.Fatal(err)
	}
	for name, at := range map[string]time.Time{"older": t0.Add(-time.Second), "same instant": t0} {
		res, err := r.svc.Record(ctx, []app.PositionInput{in("c1", 41, -4, at)})
		if err != nil || res.Stale != 1 || res.Accepted != 0 {
			t.Fatalf("%s: res=%+v err=%v", name, res, err)
		}
		if got := r.store.latest["c1"].Point.Lat; got != 40.4 {
			t.Fatalf("%s replaced the stored position: lat=%v", name, got)
		}
	}
	if len(r.pub.events) != 1 {
		t.Fatalf("a stale position was announced: %d events", len(r.pub.events))
	}
}

func TestOutOfOrderInsideOneBatch(t *testing.T) {
	r := newRig(t)
	res, err := r.svc.Record(context.Background(), []app.PositionInput{in("c1", 40.1, -3.7, t0.Add(2*time.Second)), in("c1", 40.2, -3.7, t0)})
	if err != nil || res.Accepted != 1 || res.Stale != 1 || r.store.latest["c1"].Point.Lat != 40.1 {
		t.Fatalf("res=%+v err=%v latest=%+v", res, err, r.store.latest["c1"])
	}
}

func TestInvalidBatchStoresNothing(t *testing.T) {
	r := newRig(t)
	cases := map[string][]app.PositionInput{
		"empty batch":        {},
		"latitude too big":   {in("c1", 40, -3, t0), in("c2", 90.1, 0, t0)},
		"longitude too big":  {in("c1", 0, 180.1, t0)},
		"missing courier":    {in("", 0, 0, t0)},
		"courier with space": {in("a b", 0, 0, t0)},
		"no time":            {in("c1", 0, 0, time.Time{})},
		"time in the future": {in("c1", 0, 0, t0.Add(time.Minute))},
	}
	for name, batch := range cases {
		if _, err := r.svc.Record(context.Background(), batch); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err=%v, want ErrInvalid", name, err)
		}
	}
	if len(r.store.latest) != 0 || len(r.pub.events) != 0 {
		t.Fatalf("an invalid batch left traces: %v %v", r.store.latest, r.pub.events)
	}
}

func TestVisibilityFollowsTheServicesClockNotThePhones(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	q := domain.Query{Center: domain.Point{Lat: 40.4, Lng: -3.7}, RadiusMeters: 1000, Limit: 10}
	// A phone whose clock is 2 minutes slow.
	if _, err := r.svc.Record(ctx, []app.PositionInput{in("slow", 40.4, -3.7, t0.Add(-2*time.Minute))}); err != nil {
		t.Fatal(err)
	}
	r.now = t0.Add(29 * time.Second)
	if got, err := r.svc.Nearby(ctx, q); err != nil || len(got) != 1 {
		t.Fatalf("a slow phone just heard from is not visible: got=%v err=%v", got, err)
	}
	r.now = t0.Add(31 * time.Second)
	if got, err := r.svc.Nearby(ctx, q); err != nil || len(got) != 0 {
		t.Fatalf("a courier silent for 31 s is still visible: got=%v err=%v", got, err)
	}
	// An older recorded_at arriving later never replaces a newer one, even though it is received later.
	if _, err := r.svc.Record(ctx, []app.PositionInput{in("c", 40.4, -3.7, t0.Add(31*time.Second))}); err != nil {
		t.Fatal(err)
	}
	r.now = t0.Add(40 * time.Second)
	res, err := r.svc.Record(ctx, []app.PositionInput{in("c", 41, -4, t0.Add(20*time.Second))})
	if err != nil || res.Stale != 1 || r.store.latest["c"].Point.Lat != 40.4 || !r.store.received["c"].Equal(t0.Add(31*time.Second)) {
		t.Fatalf("res=%+v err=%v latest=%+v", res, err, r.store.latest["c"])
	}
}

func TestNearbyIsNearestFirstAndIgnoresPositionsReceivedOver30SecondsAgo(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	_, err := r.svc.Record(ctx, []app.PositionInput{
		in("third", 40.402, -3.70, t0), in("first", 40.400, -3.70, t0), in("second", 40.401, -3.70, t0),
	})
	if err != nil {
		t.Fatal(err)
	}
	r.now = t0.Add(31 * time.Second) // all received 31 s ago: stale
	got, err := r.svc.Nearby(ctx, domain.Query{Center: domain.Point{Lat: 40.4, Lng: -3.7}, RadiusMeters: 1000, Limit: 10})
	if err != nil || len(got) != 0 {
		t.Fatalf("got=%v err=%v", got, err)
	}
	r.now = t0.Add(29 * time.Second) // received 29 s ago: included
	got, err = r.svc.Nearby(ctx, domain.Query{Center: domain.Point{Lat: 40.4, Lng: -3.7}, RadiusMeters: 1000, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, c := range got {
		ids = append(ids, string(c.CourierID))
	}
	if strings.Join(ids, ",") != "first,second,third" {
		t.Fatalf("order %v", ids)
	}
}

func TestNearbyRejectsInvalidQueries(t *testing.T) {
	r := newRig(t)
	for name, q := range map[string]domain.Query{
		"bad latitude":  {Center: domain.Point{Lat: 91}, RadiusMeters: 100, Limit: 1},
		"bad longitude": {Center: domain.Point{Lng: -181}, RadiusMeters: 100, Limit: 1},
		"zero radius":   {RadiusMeters: 0, Limit: 1},
		"huge radius":   {RadiusMeters: domain.MaxRadiusMeters + 1, Limit: 1},
		"no limit":      {RadiusMeters: 100},
	} {
		if _, err := r.svc.Nearby(context.Background(), q); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestStoreFailureIsReportedAndNothingIsAnnounced(t *testing.T) {
	r := newRig(t)
	r.store.err = errors.New("down")
	if _, err := r.svc.Record(context.Background(), []app.PositionInput{in("c1", 1, 1, t0)}); err == nil || errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
	if len(r.pub.events) != 0 {
		t.Fatal("announced a position that was not stored")
	}
}

func TestNothingIsLoggedAboutPositions(t *testing.T) {
	r := newRig(t)
	_, _ = r.svc.Record(context.Background(), []app.PositionInput{in("c1", 40.123456, -3.654321, t0)})
	_, _ = r.svc.Record(context.Background(), []app.PositionInput{in("c1", 99, 99, t0)})
	if strings.Contains(r.logs.String(), "40.123456") || strings.Contains(r.logs.String(), "3.654321") {
		t.Fatalf("a position reached the logs: %s", r.logs.String())
	}
}
