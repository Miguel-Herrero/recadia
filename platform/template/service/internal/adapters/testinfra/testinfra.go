// Package testinfra starts real dependencies in containers for adapter tests.
//
// Without Docker the tests are skipped locally but fail in CI (CI=true), so a
// broken Docker set-up in CI can never turn into silently skipped tests.
package testinfra

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
	tcnats "github.com/testcontainers/testcontainers-go/modules/nats"
	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// Images match platform/lite/compose.yaml.
const (
	MySQLImage = "mysql:8.4.13"
	RedisImage = "valkey/valkey:9.2.2-alpine"
	NATSImage  = "nats:2.15.4-alpine"
)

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

// MySQL starts MySQL with the service's migrations applied and returns a DSN.
func MySQL(t *testing.T) string {
	t.Helper()
	requireDocker(t)
	ctx := context.Background()
	c, err := tcmysql.Run(ctx, MySQLImage,
		tcmysql.WithDatabase("service"),
		tcmysql.WithUsername("service"),
		tcmysql.WithPassword("service"),
		tcmysql.WithScripts(migrations(t)...),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start MySQL: %v", err)
	}
	dsn, err := c.ConnectionString(ctx, "parseTime=true")
	if err != nil {
		t.Fatal(err)
	}
	return dsn
}

// Redis starts a Redis-compatible server and returns its address (host:port).
func Redis(t *testing.T) string {
	t.Helper()
	requireDocker(t)
	ctx := context.Background()
	c, err := tcredis.Run(ctx, RedisImage)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start Redis: %v", err)
	}
	host, err := c.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := c.MappedPort(ctx, "6379/tcp")
	if err != nil {
		t.Fatal(err)
	}
	return host + ":" + port.Port()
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

// migrations lists the service's migration files in order.
func migrations(t *testing.T) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate testinfra source")
	}
	dir := filepath.Join(filepath.Dir(file), "..", "..", "..", "migrations")
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations in %s: %v", dir, err)
	}
	sort.Strings(files)
	return files
}
