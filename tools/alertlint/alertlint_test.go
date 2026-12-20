package alertlint_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Miguel-Herrero/recadia/tools/alertlint"
)

func TestFile(t *testing.T) {
	cfg := alertlint.Config{SiteURL: "https://example.org/site/", DocsDir: "testdata/docs"}
	cases := map[string]struct {
		rules string
		want  string // substring of the only problem; "" means no problem
	}{
		"runbook exists":         {alert("up == 0", "https://example.org/site/runbooks/example/"), ""},
		"runbook with fragment":  {alert("up == 0", "https://example.org/site/runbooks/example/#steps"), ""},
		"no runbook":             {alert("up == 0", ""), "no runbook_url"},
		"runbook page missing":   {alert("up == 0", "https://example.org/site/runbooks/missing/"), "has no page"},
		"runbook elsewhere":      {alert("up == 0", "https://wiki.example.org/runbooks/example/"), "not on the docs site"},
		"runbook escapes docs":   {alert("up == 0", "https://example.org/site/../../alertlint_test.go"), "has no page"},
		"or vector(0)":           {alert("sum(rate(x[5m])) or vector(0) > 1", "https://example.org/site/runbooks/example/"), "or vector(0)"},
		"or on() vector(0)":      {alert("sum(rate(x[5m])) OR on() vector(0.0) > 1", "https://example.org/site/runbooks/example/"), "or vector(0)"},
		"recording or vector(0)": {"groups:\n- name: g\n  rules:\n  - record: r\n    expr: sum(x) or vector(0)\n", "or vector(0)"},
		"or (total * 0) is fine": {alert("sum(rate(e[5m])) or sum(rate(t[5m])) * 0", "https://example.org/site/runbooks/example/"), ""},
		"vector(1) is fine":      {alert("vector(1)", "https://example.org/site/runbooks/example/"), ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := filepath.Join(t.TempDir(), "rules.yml")
			if err := os.WriteFile(f, []byte(tc.rules), 0o600); err != nil {
				t.Fatal(err)
			}
			problems, err := alertlint.File(cfg, f)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case tc.want == "" && len(problems) != 0:
				t.Fatalf("unexpected problems: %v", problems)
			case tc.want != "" && (len(problems) != 1 || !strings.Contains(problems[0], tc.want)):
				t.Fatalf("problems = %v, want one containing %q", problems, tc.want)
			}
		})
	}
}

func alert(expr, runbook string) string {
	s := "groups:\n- name: g\n  rules:\n  - alert: A\n    expr: " + expr + "\n"
	if runbook != "" {
		s += "    annotations:\n      runbook_url: " + runbook + "\n"
	}
	return s
}
