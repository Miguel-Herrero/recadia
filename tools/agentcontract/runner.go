package agentcontract

import (
	"fmt"
	"strconv"
	"strings"
)

// Env is the contract as shell assignments, for runner scripts to source.
func (c *Contract) Env() string {
	var b strings.Builder
	for _, kv := range [][2]string{
		{"AGENT_NAME", c.Name},
		{"AGENT_INSTRUCTIONS", c.InstructionsPath()},
		{"AGENT_MODEL", c.Model.Default},
		{"AGENT_MAX_USD", strconv.FormatFloat(c.Budget.MaxUSD, 'f', -1, 64)},
		{"AGENT_MAX_MINUTES", strconv.Itoa(c.Budget.MaxMinutes)},
	} {
		fmt.Fprintf(&b, "%s=%s\n", kv[0], shellQuote(kv[1]))
	}
	return b.String()
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ClaudeSettings translates the contract for Claude Code (runner A). In
// dontAsk mode anything not allowed here is refused; deny rules win over allow.
func (c *Contract) ClaudeSettings() map[string]any {
	allow := []string{"TodoWrite"}
	for _, f := range c.Tools.Files {
		switch f {
		case "read":
			allow = append(allow, "Read", "Glob", "Grep")
		case "edit":
			allow = append(allow, "Edit")
		case "write":
			allow = append(allow, "Write")
		}
	}
	for _, cmd := range c.Tools.Shell.Allow {
		allow = append(allow, "Bash("+cmd+" *)")
	}
	for _, m := range c.MCP {
		// "mcp__<server>" allows every tool of that server.
		allow = append(allow, "mcp__"+m.Name)
	}
	deny := []string{"WebFetch", "WebSearch"}
	for _, p := range c.Tools.DenyRead {
		// Read rules also cover Grep and Glob; the Bash rule catches the path in a command.
		deny = append(deny, "Read("+p+")", "Read("+p+"/**)", "Bash(*"+p+"*)")
	}
	for _, cmd := range c.Tools.Shell.Deny {
		deny = append(deny, "Bash("+cmd+" *)")
	}
	return map[string]any{
		"permissions": map[string]any{
			"defaultMode":                         "dontAsk",
			"allow":                               allow,
			"deny":                                deny,
			"blockReadsOutsideWorkingDirectories": true,
		},
		"disableAllHooks":     true,
		"autoMemoryEnabled":   false,
		"includeCoAuthoredBy": false,
		"attribution":         map[string]any{"commit": "", "pr": "", "sessionUrl": false},
	}
}

// ClaudeMCP is the contract's MCP servers as a Claude Code --mcp-config file.
func (c *Contract) ClaudeMCP() map[string]any {
	servers := map[string]any{}
	for _, m := range c.MCP {
		servers[m.Name] = map[string]any{"type": "http", "url": m.URL}
	}
	return map[string]any{"mcpServers": servers}
}
