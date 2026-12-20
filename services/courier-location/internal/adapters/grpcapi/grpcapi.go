// Package grpcapi is the gRPC adapter. The template serves only the standard
// health and reflection services; the service's own API is generated from
// the protos in api/ (M1).
package grpcapi

import (
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"
)

// NewServer returns a gRPC server with tracing, health and reflection.
// Health starts NOT_SERVING; call SetServing once dependencies are up.
func NewServer() (*grpc.Server, *Health) {
	srv := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
	healthpb.RegisterHealthServer(srv, hs)
	reflection.Register(srv)
	return srv, &Health{hs: hs}
}

// Health controls the gRPC health status.
type Health struct{ hs *health.Server }

// SetServing reports the server as ready.
func (h *Health) SetServing() { h.hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING) }

// Drain reports NOT_SERVING so clients stop sending new calls.
func (h *Health) Drain() { h.hs.Shutdown() }
