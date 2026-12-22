// Command agentcontract checks agent contracts and translates them for runners.
//
//	agentcontract check CONTRACT...          problems, one per line; exit 1 if any
//	agentcontract env CONTRACT               shell assignments for the runner script
//	agentcontract claude-settings CONTRACT   Claude Code settings JSON
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/Miguel-Herrero/recadia/tools/agentcontract"
)

func main() {
	if len(os.Args) < 3 {
		usage()
	}
	switch os.Args[1] {
	case "check":
		failed := false
		for _, path := range os.Args[2:] {
			c := load(path)
			for _, p := range c.Check() {
				fmt.Printf("%s: %s\n", path, p)
				failed = true
			}
		}
		if failed {
			os.Exit(1)
		}
	case "env":
		c := valid(os.Args[2])
		fmt.Print(c.Env())
	case "claude-settings":
		c := valid(os.Args[2])
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(c.ClaudeSettings()); err != nil {
			fail(err)
		}
	case "claude-mcp":
		c := valid(os.Args[2])
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(c.ClaudeMCP()); err != nil {
			fail(err)
		}
	default:
		usage()
	}
}

func load(path string) *agentcontract.Contract {
	c, err := agentcontract.Load(path)
	if err != nil {
		fail(err)
	}
	return c
}

func valid(path string) *agentcontract.Contract {
	c := load(path)
	if p := c.Check(); len(p) > 0 {
		fail(fmt.Errorf("%s is not valid: %v", path, p))
	}
	return c
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(2)
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: agentcontract check CONTRACT... | env CONTRACT | claude-settings CONTRACT | claude-mcp CONTRACT")
	os.Exit(2)
}
