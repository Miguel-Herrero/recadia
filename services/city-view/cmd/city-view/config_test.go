package main

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaultsAreTheLiteProfileAndOpenStreetMapWithItsAttribution(t *testing.T) {
	c, err := loadConfig(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Map.TileURL != "https://tile.openstreetmap.org/{z}/{x}/{y}.png" || !strings.Contains(c.Map.Attribution, "OpenStreetMap") ||
		!strings.Contains(c.Map.Attribution, "openstreetmap.org/copyright") {
		t.Errorf("tiles: %+v", c.Map)
	}
	if c.Map.Center != [2]float64{40.4168, -3.7038} || c.HTTPAddr != ":8080" || c.View.Throttle.Seconds() != 1 {
		t.Errorf("config = %+v", c)
	}
}

func TestBadSettingsAreAllReported(t *testing.T) {
	_, err := loadConfig(env(map[string]string{
		"TILE_URL": "ftp://tiles/{z}/{x}", "TILE_ATTRIBUTION": "  ", "MAP_CENTER": "somewhere", "STALE_AFTER": "soon",
		"MAX_CLIENTS": "0", "DRAIN_DELAY": "1m", "SHUTDOWN_TIMEOUT": "10s",
	}))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{"TILE_URL must contain {y}", "http or https", "TILE_ATTRIBUTION", "MAP_CENTER", "STALE_AFTER", "MAX_CLIENTS", "DRAIN_DELAY"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no complaint about %q in %v", want, err)
		}
	}
}

func TestAnotherTileProviderCanBeConfigured(t *testing.T) {
	c, err := loadConfig(env(map[string]string{
		"TILE_URL": "https://tiles.example.test/{z}/{x}/{y}.png", "TILE_ATTRIBUTION": "© Example", "MAP_CENTER": "41.38, 2.17",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Map.TileURL != "https://tiles.example.test/{z}/{x}/{y}.png" || c.Map.Attribution != "© Example" || c.Map.Center[1] != 2.17 {
		t.Errorf("map = %+v", c.Map)
	}
}
