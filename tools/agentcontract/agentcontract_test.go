package agentcontract

import (
	"slices"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	for name, want := range map[string]string{
		"good":                 "",
		"no-push-deny":         `tools.shell.deny must include "git push"`,
		"broad-allow":          `tools.shell.allow "git" also allows the denied "git push"`,
		"missing-instructions": "instructions: instructions.md does not exist",
	} {
		t.Run(name, func(t *testing.T) {
			c, err := Load("testdata/" + name + "/builder/agent.yaml")
			if err != nil {
				t.Fatal(err)
			}
			problems := c.Check()
			if want == "" {
				if len(problems) > 0 {
					t.Fatalf("want no problems, got %v", problems)
				}
				return
			}
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, want) }) {
				t.Fatalf("want a problem containing %q, got %v", want, problems)
			}
		})
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	if _, err := Load("testdata/unknown-field/builder/agent.yaml"); err == nil || !strings.Contains(err.Error(), "secrets") {
		t.Fatalf("want an error naming the unknown field, got %v", err)
	}
}

func TestClaudeSettings(t *testing.T) {
	c, err := Load("testdata/good/builder/agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	perms := c.ClaudeSettings()["permissions"].(map[string]any)
	if perms["defaultMode"] != "dontAsk" {
		t.Errorf("defaultMode = %v, want dontAsk: anything not allowed must be refused", perms["defaultMode"])
	}
	allow, deny := perms["allow"].([]string), perms["deny"].([]string)
	for _, d := range []string{"Bash(git push *)", "Bash(gh *)", "Bash(sudo *)"} {
		if !slices.Contains(deny, d) {
			t.Errorf("deny lacks %s", d)
		}
	}
	for _, a := range allow {
		if strings.HasPrefix(a, "Bash(gh") || strings.HasPrefix(a, "Bash(git push") || a == "Bash(git *)" {
			t.Errorf("allow must not contain %s", a)
		}
	}
	if !slices.Contains(allow, "Bash(make *)") || !slices.Contains(allow, "Edit") {
		t.Errorf("allow lacks the builder's tools: %v", allow)
	}
}

func TestEnvQuotes(t *testing.T) {
	c := &Contract{Name: "it's", Model: Model{Default: "m"}, Budget: Budget{MaxUSD: 1.5, MaxMinutes: 3}}
	env := c.Env()
	for _, want := range []string{`AGENT_NAME='it'\''s'`, "AGENT_MAX_USD='1.5'", "AGENT_MAX_MINUTES='3'"} {
		if !strings.Contains(env, want) {
			t.Errorf("env lacks %s:\n%s", want, env)
		}
	}
}
