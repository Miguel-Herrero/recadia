package telemetry_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/Miguel-Herrero/recadia/platform/template/service/internal/adapters/telemetry"
)

func TestLogsCarryTraceID(t *testing.T) {
	var buf bytes.Buffer
	log := telemetry.NewLogger(&buf, slog.LevelInfo, "svc").With("k", "v")

	tp := sdktrace.NewTracerProvider()
	ctx, span := tp.Tracer("test").Start(context.Background(), "op")
	log.InfoContext(ctx, "inside a span")
	span.End()
	log.InfoContext(context.Background(), "outside a span")

	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	if len(lines) != 2 {
		t.Fatalf("got %d lines", len(lines))
	}
	var in, out map[string]any
	if err := json.Unmarshal(lines[0], &in); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(lines[1], &out); err != nil {
		t.Fatal(err)
	}
	if in["trace_id"] != span.SpanContext().TraceID().String() || in["span_id"] == nil {
		t.Errorf("log inside span: %v", in)
	}
	if in["service"] != "svc" || in["k"] != "v" {
		t.Errorf("attributes lost: %v", in)
	}
	if _, ok := out["trace_id"]; ok {
		t.Errorf("log outside a span has a trace_id: %v", out)
	}
}

func TestSetupWithoutExportIsNoop(t *testing.T) {
	shutdown, err := telemetry.Setup(context.Background(), telemetry.Config{ServiceName: "svc"})
	if err != nil {
		t.Fatal(err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}
