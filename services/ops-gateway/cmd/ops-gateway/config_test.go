package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

var required = map[string]string{"OPS_READ_DSN": "r:p@tcp(db)/", "OPS_AUDIT_DSN": "a:p@tcp(db)/recadia_ops", "OPS_MASK_KEY": "0123456789abcdef"}

func with(extra map[string]string) map[string]string {
	m := map[string]string{}
	for k, v := range required {
		m[k] = v
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func TestLoadConfig(t *testing.T) {
	c, err := loadConfig(env(with(map[string]string{"OPS_MAX_ROWS": "5", "OPS_TIME_LIMIT": "500ms"})))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.MaxRows != 5 || c.TimeLimit != 500*time.Millisecond || c.OrdersDB != "recadia" || c.OTLPExport {
		t.Errorf("config = %+v", c)
	}

	c, err = loadConfig(env(with(map[string]string{"OTEL_EXPORTER_OTLP_ENDPOINT": "http://lgtm:4317"})))
	if err != nil || !c.OTLPExport || c.MaxRows != 0 || c.TimeLimit != 0 {
		t.Errorf("an OTLP endpoint must enable export, and no cap means none: %+v, %v", c, err)
	}
}

func TestLoadConfigRejects(t *testing.T) {
	_, err := loadConfig(env(map[string]string{"OPS_MAX_ROWS": "many", "OPS_TIME_LIMIT": "soon", "LOG_LEVEL": "loud"}))
	for _, want := range []string{"OPS_READ_DSN", "OPS_AUDIT_DSN", "OPS_MASK_KEY", "OPS_MAX_ROWS", "OPS_TIME_LIMIT", "LOG_LEVEL"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not mention %s", err, want)
		}
	}
	if _, err := loadConfig(env(with(map[string]string{"OPS_MASK_KEY": "short"}))); err == nil || !strings.Contains(err.Error(), "OPS_MASK_KEY") {
		t.Errorf("a short masking key was accepted: %v", err)
	}
}
