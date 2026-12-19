package httptimeout_test

import (
	"testing"

	"github.com/Miguel-Herrero/recadia/tools/httptimeout"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), httptimeout.Analyzer, "a")
}
