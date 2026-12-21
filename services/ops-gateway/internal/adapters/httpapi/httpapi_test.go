package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/fake"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/adapters/httpapi"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/app"
	"github.com/Miguel-Herrero/recadia/services/ops-gateway/internal/domain"
)

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

type rig struct {
	srv   *httptest.Server
	audit *fake.Audit
}

func newRig(t *testing.T) *rig {
	t.Helper()
	reader := &fake.Reader{
		Orders: map[string]domain.Order{"o-1": {
			ID: "o-1", ShopID: "shop-1", CustomerID: "customer-secret-77", City: "madrid", State: "accepted",
			Dropoff: domain.Coordinates{Lat: 40.43217, Lng: -3.68123}, CreatedAt: now, UpdatedAt: now.Add(-time.Hour),
		}},
		History: map[string][]domain.StateChange{"o-1": {{State: "placed", At: now}}},
	}
	audit := &fake.Audit{}
	masker, _ := domain.NewMasker([]byte("a-key-of-at-least-16-bytes"))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	gw, err := app.New(domain.DefaultCatalog(), reader, audit, masker, &fake.Metrics{}, func() time.Time { return now }, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(httpapi.NewHandler(gw, httpapi.NewHealth(time.Second), "test", log))
	t.Cleanup(srv.Close)
	return &rig{srv: srv, audit: audit}
}

func (r *rig) get(t *testing.T, path string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, r.srv.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (r *rig) post(t *testing.T, path, body string, header ...string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, r.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (r *rig) mcp(t *testing.T, method, params string) map[string]any {
	t.Helper()
	_, body := r.post(t, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`)
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("%s: %q: %v", method, body, err)
	}
	return out
}

func TestMCPListsExactlyTheHTTPOperations(t *testing.T) {
	r := newRig(t)
	var catalog struct {
		Operations []struct{ Name string } `json:"operations"`
	}
	_, listed := r.get(t, "/v1/operations")
	if err := json.Unmarshal(listed, &catalog); err != nil {
		t.Fatal(err)
	}
	var httpNames []string
	for _, o := range catalog.Operations {
		httpNames = append(httpNames, o.Name)
	}
	var mcpNames []string
	for _, tool := range r.mcp(t, "tools/list", `{}`)["result"].(map[string]any)["tools"].([]any) {
		mcpNames = append(mcpNames, tool.(map[string]any)["name"].(string))
	}
	sort.Strings(httpNames)
	sort.Strings(mcpNames)
	if strings.Join(httpNames, ",") != strings.Join(mcpNames, ",") || len(httpNames) < 3 {
		t.Errorf("HTTP %v, MCP %v", httpNames, mcpNames)
	}
}

func TestHTTPCallIsMaskedAndRefusedWithoutIdentity(t *testing.T) {
	r := newRig(t)
	status, body := r.post(t, "/v1/operations/get_order", `{"caller":"agent:builder","purpose":"issue:85","arguments":{"order_id":"o-1"}}`)
	if status != http.StatusOK || strings.Contains(body, "customer-secret-77") || strings.Contains(body, "40.43217") || !strings.Contains(body, `"row_count":2`) {
		t.Errorf("%d %s", status, body)
	}
	status, body = r.post(t, "/v1/operations/get_order", `{"arguments":{"order_id":"o-1"}}`)
	if status != http.StatusForbidden || strings.Contains(body, "shop-1") {
		t.Errorf("without identity: %d %s", status, body)
	}
	status, _ = r.post(t, "/v1/operations/run_sql", `{"caller":"agent:builder","purpose":"issue:85","arguments":{}}`)
	if status != http.StatusNotFound {
		t.Errorf("unknown operation: %d", status)
	}
	status, _ = r.post(t, "/v1/operations/get_order", `not json`)
	if status != http.StatusBadRequest {
		t.Errorf("not JSON: %d", status)
	}
	if n := len(r.audit.Entries()); n != 4 {
		t.Errorf("%d audit entries for 4 calls, one of them unreadable", n)
	}
}

func TestMCPToolCall(t *testing.T) {
	r := newRig(t)
	out := r.mcp(t, "tools/call", `{"name":"get_order","arguments":{"caller":"agent:builder","purpose":"issue:85","order_id":"o-1"}}`)
	res := out["result"].(map[string]any)
	text := res["content"].([]any)[0].(map[string]any)["text"].(string)
	if res["isError"] != false || strings.Contains(text, "customer-secret-77") || !strings.Contains(text, `"row_count":2`) {
		t.Errorf("%v", out)
	}

	out = r.mcp(t, "tools/call", `{"name":"get_order","arguments":{"order_id":"o-1"}}`)
	if res := out["result"].(map[string]any); res["isError"] != true || !strings.Contains(res["content"].([]any)[0].(map[string]any)["text"].(string), "caller") {
		t.Errorf("a tool call without identity must be an error that says why: %v", out)
	}
	out = r.mcp(t, "tools/call", `{"name":"run_sql","arguments":{"caller":"agent:builder","purpose":"issue:85"}}`)
	if out["error"] == nil {
		t.Errorf("an unknown tool must be a protocol error: %v", out)
	}
	if n := len(r.audit.Entries()); n != 3 {
		t.Errorf("%d audit entries for 3 calls", n)
	}
}

func TestMCPHandshake(t *testing.T) {
	r := newRig(t)
	init := r.mcp(t, "initialize", `{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`)["result"].(map[string]any)
	if init["protocolVersion"] != "2025-03-26" || init["serverInfo"].(map[string]any)["name"] == "" {
		t.Errorf("initialize = %v", init)
	}
	if status, _ := r.post(t, "/mcp", `{"jsonrpc":"2.0","method":"notifications/initialized"}`); status != http.StatusAccepted {
		t.Errorf("a notification got %d, want 202", status)
	}
	if out := r.mcp(t, "ping", `{}`); out["result"] == nil {
		t.Errorf("ping = %v", out)
	}
	if out := r.mcp(t, "resources/list", `{}`); out["error"] == nil {
		t.Errorf("an unsupported method must be an error: %v", out)
	}
	if status, _ := r.get(t, "/mcp"); status != http.StatusMethodNotAllowed {
		t.Errorf("GET /mcp = %d", status)
	}
}

func TestAWebPageCannotReachIt(t *testing.T) {
	r := newRig(t)
	body := `{"caller":"agent:builder","purpose":"issue:85","arguments":{"order_id":"o-1"}}`
	if status, _ := r.post(t, "/v1/operations/get_order", body, "Origin", "https://evil.example"); status != http.StatusForbidden {
		t.Errorf("a request with an Origin got %d", status)
	}
	if status, _ := r.post(t, "/mcp", `{}`, "Origin", "https://evil.example"); status != http.StatusForbidden {
		t.Errorf("an MCP request with an Origin got %d", status)
	}
	if status, _ := r.post(t, "/v1/operations/get_order", body, "Content-Type", "text/plain"); status != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain got %d", status)
	}
	if n := len(r.audit.Entries()); n != 0 {
		t.Errorf("%d entries: a call that never reached the use case was recorded as one", n)
	}
}
