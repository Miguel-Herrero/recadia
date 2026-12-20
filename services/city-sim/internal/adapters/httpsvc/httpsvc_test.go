package httpsvc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/adapters/httpsvc"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

var planned = domain.PlannedOrder{
	Ref: "o0001", ShopID: "shop-001", CustomerID: "customer-0001",
	Pickup: domain.Point{Lat: 40.41, Lng: -3.70}, Dropoff: domain.Point{Lat: 40.42, Lng: -3.69},
}

func TestPlaceSendsTheOrderWithItsKey(t *testing.T) {
	var got map[string]any
	var key string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key = r.Header.Get("Idempotency-Key")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	}))
	defer srv.Close()
	id, err := httpsvc.NewOrders(srv.URL, "madrid").Place(context.Background(), planned, "run-o0001")
	if err != nil || id != "abc" {
		t.Fatalf("id %q err %v", id, err)
	}
	if key != "run-o0001" || got["city"] != "madrid" || got["shop_id"] != "shop-001" {
		t.Errorf("key %q body %v", key, got)
	}
	if p, _ := got["pickup"].(map[string]any); p["lat"] != 40.41 {
		t.Errorf("pickup %v", got["pickup"])
	}
}

func TestPlaceRetriesWhatCanBeRetriedAndOnlyThat(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	}))
	defer srv.Close()
	if _, err := httpsvc.NewOrders(srv.URL, "madrid").Place(context.Background(), planned, "k"); err != nil || calls.Load() != 2 {
		t.Errorf("a 503 was not retried: calls %d err %v", calls.Load(), err)
	}

	calls.Store(0)
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer bad.Close()
	if _, err := httpsvc.NewOrders(bad.URL, "madrid").Place(context.Background(), planned, "k"); err == nil || calls.Load() != 1 {
		t.Errorf("a 400 was retried or accepted: calls %d err %v", calls.Load(), err)
	}
}

func TestATransitionIsNeverRepeated(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if err := httpsvc.NewOrders(srv.URL, "madrid").Transition(context.Background(), "abc", "accepted"); err == nil || calls.Load() != 1 {
		t.Errorf("calls %d err %v", calls.Load(), err)
	}
}

func TestATimeoutIsAFailureNotAHang(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := httpsvc.NewOrders(srv.URL, "madrid").Transition(ctx, "abc", "accepted"); err == nil {
		t.Error("no error from a service that never answers")
	}
}

func TestRespondTreatsAConflictAsTooLate(t *testing.T) {
	status := http.StatusOK
	var body map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/v1/offers/off-1/response" {
			t.Errorf("path %s", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	d := httpsvc.NewDispatch(srv.URL)
	if out, err := d.Respond(context.Background(), "off-1", "c1", true); err != nil || out != ports.Taken {
		t.Errorf("200: %v %v", out, err)
	}
	if body["response"] != "accept" || body["courier_id"] != "c1" {
		t.Errorf("body %v", body)
	}
	status = http.StatusConflict
	if out, err := d.Respond(context.Background(), "off-1", "c1", false); err != nil || out != ports.Gone || body["response"] != "reject" {
		t.Errorf("409: %v %v %v", out, err, body)
	}
	status = http.StatusNotFound
	if _, err := d.Respond(context.Background(), "off-1", "c1", true); err == nil {
		t.Error("a 404 is not an answer that counted or came too late")
	}
}

func TestReportSendsABatch(t *testing.T) {
	var body struct {
		Positions []struct {
			CourierID  string  `json:"courier_id"`
			Lat        float64 `json:"lat"`
			RecordedAt string  `json:"recorded_at"`
		} `json:"positions"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	at := time.Date(2026, 12, 20, 21, 0, 0, 5_000_000, time.UTC)
	err := httpsvc.NewFleet(srv.URL).Report(context.Background(), []ports.Position{{CourierID: "c1", At: domain.Point{Lat: 40.4, Lng: -3.7}, RecordedAt: at}})
	if err != nil || len(body.Positions) != 1 || body.Positions[0].CourierID != "c1" || body.Positions[0].RecordedAt != "2026-12-20T21:00:00.005Z" {
		t.Errorf("err %v body %+v", err, body)
	}
}
