package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfigDefaultsMatchTheIssue(t *testing.T) {
	c, err := loadConfig(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	// A courier disappears 30 s after their last position, and it is deleted
	// within an hour: the janitor sweeps early enough that nothing is older.
	if c.Freshness != 30*time.Second || c.Retention != time.Hour || c.JanitorInterval != time.Minute {
		t.Errorf("config = %+v", c)
	}
	if c.HTTPAddr != ":8080" || c.RedisCacheAddr != "127.0.0.1:6379" || c.OTLPExport {
		t.Errorf("config = %+v", c)
	}
}

func TestLoadConfigRefusesNonsense(t *testing.T) {
	_, err := loadConfig(env(map[string]string{"RETENTION": "soon", "LOG_LEVEL": "loud", "OTEL_EXPORT": "maybe"}))
	for _, want := range []string{"RETENTION", "LOG_LEVEL", "OTEL_EXPORT"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not mention %s", err, want)
		}
	}
	_, err = loadConfig(env(map[string]string{"RETENTION": "20s", "JANITOR_INTERVAL": "1m"}))
	if err == nil || !strings.Contains(err.Error(), "JANITOR_INTERVAL") {
		t.Errorf("a janitor slower than retention must be refused: %v", err)
	}
	_, err = loadConfig(env(map[string]string{"RETENTION": "20s", "JANITOR_INTERVAL": "1s"}))
	if err == nil || !strings.Contains(err.Error(), "FRESHNESS") {
		t.Errorf("freshness longer than retention must be refused: %v", err)
	}
}
