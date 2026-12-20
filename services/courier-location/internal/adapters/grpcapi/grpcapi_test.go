package grpcapi_test

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"

	"github.com/Miguel-Herrero/recadia/services/courier-location/internal/adapters/grpcapi"
)

func TestHealthFollowsLifecycle(t *testing.T) {
	lis := bufconn.Listen(1 << 20)
	srv, health := grpcapi.NewServer()
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := healthpb.NewHealthClient(conn)

	status := func() healthpb.HealthCheckResponse_ServingStatus {
		t.Helper()
		resp, err := client.Check(context.Background(), &healthpb.HealthCheckRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return resp.GetStatus()
	}
	if s := status(); s != healthpb.HealthCheckResponse_NOT_SERVING {
		t.Errorf("before start: %v", s)
	}
	health.SetServing()
	if s := status(); s != healthpb.HealthCheckResponse_SERVING {
		t.Errorf("after start: %v", s)
	}
	health.Drain()
	if s := status(); s != healthpb.HealthCheckResponse_NOT_SERVING {
		t.Errorf("while draining: %v", s)
	}
}
