// Package testinfra starts a real MySQL in a container for adapter tests.
//
// Without Docker the tests are skipped locally but fail in CI (CI=true), so a
// broken Docker set-up in CI can never turn into silently skipped tests.
package testinfra

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/client"
	"github.com/testcontainers/testcontainers-go"
	tcmysql "github.com/testcontainers/testcontainers-go/modules/mysql"
)

// MySQLImage matches platform/lite/compose.yaml.
const MySQLImage = "mysql:8.4.13"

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

// Databases the gateway reads and writes, as the lite profile names them.
const (
	OrdersDB   = "recadia"
	DispatchDB = "recadia_dispatch"
	OpsDB      = "recadia_ops"
)

// Passwords of the test server's accounts.
const (
	RootPassword   = "test"
	ReaderPassword = "reader-test"
	AuditPassword  = "audit-test"
)

// MySQL starts a MySQL holding the three databases, each with the migrations of the service that
// owns it (the orders and dispatch ones are read from their services' directories, so a change to
// their schema that breaks the gateway fails here), and the two accounts of grants.sql, exactly as
// the lite profile creates them. It returns the host and port.
func MySQL(t *testing.T) (host, port string) {
	t.Helper()
	requireDocker(t)
	ctx := context.Background()
	scripts := []string{}
	add := func(name, sql string) { scripts = append(scripts, writeScript(t, name, sql)) }
	for i, d := range []struct{ db, service string }{{OrdersDB, "orders"}, {DispatchDB, "dispatch"}, {OpsDB, "ops-gateway"}} {
		add(fmt.Sprintf("%d-%s.sql", i+1, d.db), "CREATE DATABASE IF NOT EXISTS `"+d.db+"`; USE `"+d.db+"`;\n"+concat(t, d.service))
	}
	grants := strings.NewReplacer("__OPS_READER_PASSWORD__", ReaderPassword, "__OPS_AUDIT_PASSWORD__", AuditPassword).
		Replace(read(t, filepath.Join(serviceDir(t, "ops-gateway"), "grants.sql")))
	add("9-grants.sql", grants)
	c, err := tcmysql.Run(ctx, MySQLImage,
		tcmysql.WithUsername("root"), tcmysql.WithPassword(RootPassword),
		tcmysql.WithScripts(scripts...),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start MySQL: %v", err)
	}
	if host, err = c.Host(ctx); err != nil {
		t.Fatal(err)
	}
	p, err := c.MappedPort(ctx, "3306/tcp")
	if err != nil {
		t.Fatal(err)
	}
	return host, p.Port()
}

// writeScript writes an initialisation script; the server runs them in the order of their names.
func writeScript(t *testing.T, name, sql string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(f, []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func serviceDir(t *testing.T, service string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate testinfra source")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", service)
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // a file of this repository
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// concat joins the migration files of services/<service>, in order.
func concat(t *testing.T, service string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(serviceDir(t, service), "migrations", "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations of %s: %v", service, err)
	}
	sort.Strings(files)
	var out strings.Builder
	for _, f := range files {
		out.WriteString(read(t, f) + "\n")
	}
	return out.String()
}
