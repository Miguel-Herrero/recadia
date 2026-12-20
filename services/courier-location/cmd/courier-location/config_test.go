package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"POSITION_RETENTION": "10m"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.Retention != 10*time.Minute || c.SweepInterval != time.Minute || c.OTLPExport {
		t.Errorf("config = %+v", c)
	}

	c, err = loadConfig(env(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://lgtm:4317"}))
	if err != nil || !c.OTLPExport || c.Retention != 30*time.Minute {
		t.Errorf("an OTLP endpoint must enable export, and the default retention is 30 minutes: %+v, %v", c, err)
	}

	_, err = loadConfig(env(map[string]string{"SWEEP_INTERVAL": "soon", "LOG_LEVEL": "loud", "OTEL_EXPORT": "maybe"}))
	for _, want := range []string{"SWEEP_INTERVAL", "LOG_LEVEL", "OTEL_EXPORT"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not mention %s", err, want)
		}
	}
}

func TestRetentionCannotOutliveTheLegalHour(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"retention over an hour":        {"POSITION_RETENTION": "61m"},
		"retention plus sweep too long": {"POSITION_RETENTION": "59m30s", "SWEEP_INTERVAL": "1m"},
		"retention shorter than 30 s":   {"POSITION_RETENTION": "10s"},
		"no sweeping":                   {"SWEEP_INTERVAL": "0s"},
	} {
		if _, err := loadConfig(env(vars)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := loadConfig(env(map[string]string{"POSITION_RETENTION": "58m", "SWEEP_INTERVAL": "1m"})); err != nil {
		t.Errorf("58m + 1m rejected: %v", err)
	}
}
