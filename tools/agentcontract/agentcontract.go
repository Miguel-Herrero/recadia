// Package agentcontract reads and checks agent contracts (agents/<name>/agent.yaml)
// and translates them for a runner. See docs/playbook/agents.md.
package agentcontract

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Contract is what an agent may do, whatever harness runs it.
type Contract struct {
	Name         string   `yaml:"name"`
	Description  string   `yaml:"description"`
	Instructions string   `yaml:"instructions"`
	Trigger      Trigger  `yaml:"trigger"`
	Model        Model    `yaml:"model"`
	Budget       Budget   `yaml:"budget"`
	Tools        Tools    `yaml:"tools"`
	GitHub       string   `yaml:"github"`
	MCP          []MCP    `yaml:"mcp"`
	Cannot       []string `yaml:"cannot"`

	dir string
}

// Trigger says which issues the agent picks up.
type Trigger struct {
	Labels []string `yaml:"labels"`
}

// Model is the model a run uses unless the caller overrides it.
type Model struct {
	Default string `yaml:"default"`
}

// Budget bounds one run.
type Budget struct {
	MaxUSD     float64 `yaml:"max_usd"`
	MaxMinutes int     `yaml:"max_minutes"`
}

// MCP is a Model Context Protocol server the agent is connected to, over streamable HTTP.
// Each one is read-only by itself (the server holds that limit, not the agent): the contract
// only decides which servers an agent can call.
type MCP struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

// Tools lists file access and the shell commands the agent may run, by prefix.
type Tools struct {
	Files []string `yaml:"files"`
	// DenyRead are paths the agent may never read, whatever else allows it. A leading ~ is the
	// home directory. Every runner must translate them.
	DenyRead []string `yaml:"deny_read"`
	Shell    Shell    `yaml:"shell"`
}

// Shell holds command prefixes ("git commit" covers "git commit -m x").
type Shell struct {
	Allow []string `yaml:"allow"`
	Deny  []string `yaml:"deny"`
}

// RequiredDeny is denied to every agent: pushing and GitHub access belong to the
// runner, and credentials never reach an agent.
var RequiredDeny = []string{"git push", "gh", "sudo"}

var (
	nameRE    = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	commandRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*( [a-z0-9-][a-z0-9._-]*)*$`)
	fileTools = []string{"read", "edit", "write"}
	mcpURLRE  = regexp.MustCompile(`^http://(127\.0\.0\.1|localhost)(:[0-9]+)?/[a-z0-9/_-]*$`)
	readPath  = regexp.MustCompile(`^(~|/)[A-Za-z0-9._/-]*[A-Za-z0-9_-]$`)
)

// Load reads a contract and rejects unknown fields.
func Load(path string) (*Contract, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is a contract named by the caller.
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Contract
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.dir = filepath.Dir(path)
	return &c, nil
}

// Check returns every problem in the contract; none means it is valid.
func (c *Contract) Check() []string {
	var p []string
	add := func(format string, a ...any) { p = append(p, fmt.Sprintf(format, a...)) }

	switch {
	case !nameRE.MatchString(c.Name):
		add("name %q: lowercase letters, digits and dashes", c.Name)
	case filepath.Base(c.dir) != c.Name:
		add("name %q must match its directory %q", c.Name, filepath.Base(c.dir))
	}
	if strings.TrimSpace(c.Description) == "" {
		add("description is empty")
	}
	if c.Instructions == "" {
		add("instructions: no file named")
	} else if _, err := os.Stat(c.InstructionsPath()); err != nil {
		add("instructions: %s does not exist", c.Instructions)
	}
	if c.Model.Default == "" {
		add("model.default is empty")
	}
	if c.Budget.MaxUSD <= 0 {
		add("budget.max_usd must be above 0")
	}
	if c.Budget.MaxMinutes <= 0 {
		add("budget.max_minutes must be above 0")
	}
	for _, f := range c.Tools.Files {
		if !slices.Contains(fileTools, f) {
			add("tools.files: unknown %q (one of %s)", f, strings.Join(fileTools, ", "))
		}
	}
	for _, list := range [][]string{c.Tools.Shell.Allow, c.Tools.Shell.Deny} {
		for _, cmd := range list {
			if !commandRE.MatchString(cmd) {
				add("tools.shell: %q is not a plain command prefix", cmd)
			}
		}
	}
	for _, d := range RequiredDeny {
		if !slices.Contains(c.Tools.Shell.Deny, d) {
			add("tools.shell.deny must include %q", d)
		}
	}
	for _, a := range c.Tools.Shell.Allow {
		for _, d := range c.Tools.Shell.Deny {
			if covers(a, d) {
				add("tools.shell.allow %q also allows the denied %q", a, d)
			}
		}
	}
	for _, d := range c.Tools.DenyRead {
		if !readPath.MatchString(d) {
			add("tools.deny_read: %q must be an absolute path or start with ~/, without wildcards", d)
		}
	}
	seen := map[string]bool{}
	for _, m := range c.MCP {
		switch {
		case !nameRE.MatchString(m.Name):
			add("mcp: name %q: lowercase letters, digits and dashes", m.Name)
		case seen[m.Name]:
			add("mcp: %q is listed twice", m.Name)
		case !mcpURLRE.MatchString(m.URL):
			add("mcp %s: url %q must be a plain http URL on the loopback", m.Name, m.URL)
		}
		seen[m.Name] = true
	}
	if c.GitHub != "none" && c.GitHub != "read" {
		add("github must be none or read, not %q", c.GitHub)
	}
	if len(c.Cannot) == 0 {
		add("cannot is empty: say what the agent may never do")
	}
	return p
}

// InstructionsPath is the instructions file, relative to the contract.
func (c *Contract) InstructionsPath() string { return filepath.Join(c.dir, c.Instructions) }

// covers reports whether the prefix allow also matches every command under deny.
func covers(allow, deny string) bool {
	return allow == deny || strings.HasPrefix(deny, allow+" ")
}
