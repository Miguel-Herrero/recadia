package main

import (
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestLoadConfig(t *testing.T) {
	c, err := loadConfig(env(map[string]string{"MYSQL_DSN": "u:p@tcp(db)/x", "OFFER_TTL": "8s"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.Dispatch.OfferTTL != 8*time.Second || c.Dispatch.FirstOfferTarget != 30*time.Second || c.OTLPExport {
		t.Errorf("config = %+v", c)
	}

	c, err = loadConfig(env(map[string]string{"MYSQL_DSN": "x", "OTEL_EXPORTER_OTLP_ENDPOINT": "http://lgtm:4317"}))
	if err != nil || !c.OTLPExport {
		t.Errorf("an OTLP endpoint must enable export: %+v, %v", c, err)
	}

	_, err = loadConfig(env(map[string]string{"OFFER_TTL": "soon", "SEARCH_RADIUS_M": "-3", "LOG_LEVEL": "loud", "OTEL_EXPORT": "maybe"}))
	for _, want := range []string{"MYSQL_DSN", "OFFER_TTL", "SEARCH_RADIUS_M", "LOG_LEVEL", "OTEL_EXPORT"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error %v does not mention %s", err, want)
		}
	}
}
