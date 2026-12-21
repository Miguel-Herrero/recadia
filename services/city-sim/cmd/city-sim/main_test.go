package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := realMain(context.Background(), args, func(string) string { return "" }, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestPlanIsTheSameForTheSameSeedAndNotForAnother(t *testing.T) {
	same := func(seed string) string {
		code, out, errOut := run(t, "plan", "-scenario", "../../scenarios/dinner-peak.json", "-seed", seed)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		return out
	}
	a, b, c := same("11"), same("11"), same("12")
	if a != b {
		t.Error("the same seed planned different actions")
	}
	if a == c {
		t.Error("another seed planned the same actions")
	}
	if !strings.Contains(a, "order_placed o0001") || !strings.Contains(a, "courier_online") {
		t.Errorf("the plan lists no actions:\n%.300s", a)
	}
}

func TestValidateAcceptsTheShippedScenariosAndRejectsAMisspeltOne(t *testing.T) {
	code, out, errOut := run(t, "validate", "-dir", "../../scenarios")
	if code != 0 || !strings.Contains(out, "ok dinner-peak") {
		t.Fatalf("exit %d, out %q, err %q", code, out, errOut)
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "typo.json")
	if err := os.WriteFile(bad, []byte(`{"name":"typo","city":"madrid","seed":1,"duration":"1h","scale":0.05,"sped":10,"demand":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(t, "validate", bad); code == 0 || !strings.Contains(errOut, "sped") {
		t.Errorf("exit %d, err %q: a misspelt setting was accepted", code, errOut)
	}
}

func TestUsage(t *testing.T) {
	if code, _, _ := run(t); code != 2 {
		t.Errorf("no command: exit %d", code)
	}
	if code, _, _ := run(t, "dance"); code != 2 {
		t.Errorf("unknown command: exit %d", code)
	}
	if code, _, errOut := run(t, "run"); code != 1 || !strings.Contains(errOut, "-scenario") {
		t.Errorf("no scenario: exit %d %q", code, errOut)
	}
}

func TestConfigDefaultsAreTheLiteProfile(t *testing.T) {
	env := map[string]string{"ORDERS_HTTP_PORT": "18080", "REPORT_EVERY": "2s"}
	c, err := loadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if c.OrdersURL != "http://127.0.0.1:18080" || c.LocationURL != "http://127.0.0.1:8081" || c.DispatchURL != "http://127.0.0.1:8082" || c.NATSURL != "nats://127.0.0.1:4222" {
		t.Errorf("%+v", c)
	}
	env["REPORT_EVERY"] = "40s"
	if _, err := loadConfig(func(k string) string { return env[k] }); err == nil {
		t.Error("a report interval longer than the freshness of a position was accepted")
	}
}
