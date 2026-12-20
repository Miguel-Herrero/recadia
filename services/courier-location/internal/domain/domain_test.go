package domain_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/domain"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func TestNewPosition(t *testing.T) {
	madrid := domain.Point{Lat: 40.4168, Lng: -3.7038}
	if _, err := domain.NewPosition("courier-1", madrid, now.Add(-time.Second), now); err != nil {
		t.Fatal(err)
	}
	bad := map[string]struct {
		courier string
		p       domain.Point
		at      time.Time
	}{
		"latitude over 90":     {"c", domain.Point{Lat: 90.1, Lng: 0}, now},
		"longitude under -180": {"c", domain.Point{Lat: 0, Lng: -180.1}, now},
		"NaN":                  {"c", domain.Point{Lat: math.NaN(), Lng: 0}, now},
		"empty courier":        {"", madrid, now},
		"courier with space":   {"a b", madrid, now},
		"no time":              {"c", madrid, time.Time{}},
		"far in the future":    {"c", madrid, now.Add(2 * time.Minute)},
	}
	for name, c := range bad {
		_, err := domain.NewPosition(c.courier, c.p, c.at, now)
		if !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "90.1") {
			t.Errorf("%s: the error carries the coordinates: %v", name, err)
		}
	}
}

func TestSearchValidate(t *testing.T) {
	ok := domain.Search{Center: domain.Point{Lat: 40, Lng: -3}, RadiusM: 1000, Limit: 10}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]domain.Search{
		"no radius":     {Center: ok.Center, RadiusM: 0, Limit: 10},
		"huge radius":   {Center: ok.Center, RadiusM: domain.MaxRadiusM + 1, Limit: 10},
		"bad center":    {Center: domain.Point{Lat: 91}, RadiusM: 10, Limit: 10},
		"limit too big": {Center: ok.Center, RadiusM: 10, Limit: domain.MaxLimit + 1},
	} {
		if err := s.Validate(); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
