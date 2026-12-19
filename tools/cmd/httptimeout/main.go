// Command httptimeout runs the httptimeout analyzer.
package main

import (
	"github.com/Miguel-Herrero/recadia/tools/httptimeout"
	"golang.org/x/tools/go/analysis/singlechecker"
)

func main() { singlechecker.Main(httptimeout.Analyzer) }
