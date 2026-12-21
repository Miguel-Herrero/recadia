package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbe(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" {
			t.Errorf("path = %s, want /readyz", r.URL.Path)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	env := func(k string) string {
		if k == "HTTP_ADDR" {
			return addr
		}
		return ""
	}

	if err := probe(context.Background(), env); err != nil {
		t.Fatalf("ready service: %v", err)
	}
	status = http.StatusServiceUnavailable
	if err := probe(context.Background(), env); err == nil {
		t.Fatal("a service that is not ready must fail the probe")
	}
	srv.Close()
	if err := probe(context.Background(), env); err == nil {
		t.Fatal("no service listening must fail the probe")
	}
}
