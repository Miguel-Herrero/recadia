package httpapi_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/dispatch/internal/domain"
)

type fakeOffers struct {
	err     error
	gotID   domain.OfferID
	gotWho  domain.CourierID
	gotYes  bool
	called  int
	offered domain.Offer
}

func (f *fakeOffers) Respond(_ context.Context, id domain.OfferID, who domain.CourierID, accept bool) (domain.Offer, error) {
	f.called++
	f.gotID, f.gotWho, f.gotYes = id, who, accept
	return f.offered, f.err
}

func post(t *testing.T, h http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestRespond(t *testing.T) {
	offered := domain.Offer{ID: "of1", OrderID: "o1", CourierID: "c1", Status: domain.OfferAccepted, ExpiresAt: time.Unix(0, 0).UTC()}
	tests := []struct {
		name     string
		body     string
		err      error
		want     int
		reaches  bool
		accepted bool
	}{
		{"accept", `{"courier_id":"c1","response":"accept"}`, nil, 200, true, true},
		{"reject", `{"courier_id":"c1","response":"reject"}`, nil, 200, true, false},
		{"another courier's offer looks like no offer", `{"courier_id":"c2","response":"accept"}`, domain.ErrNotFound, 404, true, true},
		{"offer no longer open", `{"courier_id":"c1","response":"accept"}`, domain.ErrOfferClosed, 409, true, true},
		{"unexpected failure hides the cause", `{"courier_id":"c1","response":"accept"}`, fmt.Errorf("db: secret detail"), 500, true, true},
		{"unknown answer", `{"courier_id":"c1","response":"maybe"}`, nil, 400, false, false},
		{"no courier", `{"response":"accept"}`, nil, 400, false, false},
		{"unknown field", `{"courier_id":"c1","response":"accept","x":1}`, nil, 400, false, false},
		{"not JSON", `nope`, nil, 400, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeOffers{err: tt.err, offered: offered}
			h := httpapi.NewHandler(f, httpapi.NewHealth(time.Second), slog.New(slog.NewTextHandler(io.Discard, nil)))
			rec := post(t, h, "/v1/offers/of1/response", tt.body)
			if rec.Code != tt.want {
				t.Fatalf("status %d, want %d: %s", rec.Code, tt.want, rec.Body)
			}
			if (f.called == 1) != tt.reaches {
				t.Errorf("use case called %d times, want reached=%v", f.called, tt.reaches)
			}
			if tt.reaches && (f.gotID != "of1" || f.gotYes != tt.accepted) {
				t.Errorf("use case got %q accept=%v", f.gotID, f.gotYes)
			}
			if strings.Contains(rec.Body.String(), "secret detail") {
				t.Errorf("the response leaks an internal error: %s", rec.Body)
			}
		})
	}
}

func TestHealth(t *testing.T) {
	failing := httpapi.NewHealth(time.Second, httpapi.Check{Name: "mysql", Fn: func(context.Context) error { return fmt.Errorf("down") }})
	h := httpapi.NewHandler(&fakeOffers{}, failing, slog.New(slog.NewTextHandler(io.Discard, nil)))
	get := func(path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody))
		return rec.Code
	}
	if got := get("/healthz"); got != 200 {
		t.Errorf("liveness %d, want 200 even when a dependency is down", got)
	}
	if got := get("/readyz"); got != 503 {
		t.Errorf("readiness %d, want 503 when a dependency is down", got)
	}
}
