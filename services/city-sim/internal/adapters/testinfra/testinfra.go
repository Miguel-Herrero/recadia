// Package testinfra starts real dependencies in containers for adapter tests.
//
// Without Docker the tests are skipped locally but fail in CI (CI=true), so a
// broken Docker set-up in CI can never turn into silently skipped tests.
package testinfra

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
	tcnats "github.com/testcontainers/testcontainers-go/modules/nats"
)

// NATSImage matches platform/lite/compose.yaml.
const NATSImage = "nats:2.15.4-alpine"

func requireDocker(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("adapter test needs Docker; skipped with -short")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cli, err := testcontainers.NewDockerClientWithOpts(ctx)
	if err == nil {
		_, err = cli.Ping(ctx, client.PingOptions{})
		_ = cli.Close()
	}
	if err == nil {
		return
	}
	if os.Getenv("CI") != "" {
		t.Fatalf("Docker is required in CI: %v", err)
	}
	t.Skipf("Docker not available, skipping adapter test: %v", err)
}

// NATS starts NATS with JetStream and returns its URL.
func NATS(t *testing.T) string {
	t.Helper()
	requireDocker(t)
	ctx := context.Background()
	c, err := tcnats.Run(ctx, NATSImage)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start NATS: %v", err)
	}
	url, err := c.ConnectionString(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return url
}
