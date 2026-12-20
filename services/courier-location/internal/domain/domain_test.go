package domain_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func TestPointValidation(t *testing.T) {
	good := []domain.Point{{0, 0}, {85, 180}, {-85, -180}, {40.4168, -3.7038}}
	bad := []domain.Point{{90, 0}, {85.1, 0}, {-85.1, 0}, {0, 180.0001}, {0, -180.0001}, {math.NaN(), 0}, {0, math.Inf(1)}}
	for _, p := range good {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	for _, p := range bad {
		if err := p.Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%+v: err=%v", p, err)
		}
	}
}

func TestNewPositionAllowsSmallClockSkewOnly(t *testing.T) {
	p := domain.Point{Lat: 1, Lng: 1}
	if _, err := domain.NewPosition("c", p, now.Add(domain.MaxClockSkew), now); err != nil {
		t.Fatal(err)
	}
	if _, err := domain.NewPosition("c", p, now.Add(domain.MaxClockSkew+time.Second), now); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("err=%v", err)
	}
}

func TestEventIDIsStableForTheSamePosition(t *testing.T) {
	p, _ := domain.NewPosition("c1", domain.Point{Lat: 1, Lng: 2}, now, now)
	a, err := domain.NewPositionEvent(p)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := domain.NewPositionEvent(p)
	if a.ID != b.ID || a.ID == "" {
		t.Fatalf("ids %q %q", a.ID, b.ID)
	}
	var payload domain.PositionEventPayload
	if err := json.Unmarshal(a.Payload, &payload); err != nil || payload.CourierID != "c1" || payload.Lat != 1 || payload.Lng != 2 {
		t.Fatalf("payload %s err=%v", a.Payload, err)
	}
}
