// Package alertlint checks Prometheus rule files for two rules of ours:
// every alert links to a runbook page that exists in docs/, and no rule hides
// missing series with "or vector(0)".
package alertlint

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type ruleFile struct {
	Groups []struct {
		Name  string `yaml:"name"`
		Rules []struct {
			Alert       string            `yaml:"alert"`
			Record      string            `yaml:"record"`
			Expr        string            `yaml:"expr"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"rules"`
	} `yaml:"groups"`
}

// orVectorZero matches "or vector(0)" and "or on() vector(0)", any spacing or case.
var orVectorZero = regexp.MustCompile(`(?i)\bor\s*(on\s*\([^)]*\)\s*)?vector\s*\(\s*0*\.?0*\s*\)`)

// Config says where runbooks live.
type Config struct {
	// SiteURL is the published docs site, ending in a slash.
	SiteURL string
	// DocsDir is the docs/ directory the site is built from.
	DocsDir string
}

// File returns one message per problem in a rule file.
func File(cfg Config, file string) ([]string, error) {
	data, err := os.ReadFile(file) //nolint:gosec // the files to lint are the command line arguments
	if err != nil {
		return nil, err
	}
	var rf ruleFile
	if err := yaml.Unmarshal(data, &rf); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	var problems []string
	report := func(group, name, msg string) {
		problems = append(problems, fmt.Sprintf("%s: %s/%s: %s", file, group, name, msg))
	}
	for _, g := range rf.Groups {
		for _, r := range g.Rules {
			name := r.Alert + r.Record
			if orVectorZero.MatchString(r.Expr) {
				report(g.Name, name, `"or vector(0)" turns a missing series into a healthy 0; use "or (total * 0)" or let it be empty`)
			}
			if r.Alert == "" {
				continue
			}
			runbook := r.Annotations["runbook_url"]
			if runbook == "" {
				report(g.Name, name, "no runbook_url annotation")
				continue
			}
			if msg := checkRunbook(cfg, runbook); msg != "" {
				report(g.Name, name, msg)
			}
		}
	}
	return problems, nil
}

// checkRunbook maps a docs site URL to its page in docs/: with MkDocs
// directory URLs, <site>/a/b/ is docs/a/b.md or docs/a/b/index.md.
func checkRunbook(cfg Config, runbook string) string {
	u, err := url.Parse(runbook)
	if err != nil {
		return fmt.Sprintf("runbook_url %q is not a URL", runbook)
	}
	u.Fragment = ""
	rel, ok := strings.CutPrefix(u.String(), cfg.SiteURL)
	if !ok {
		return fmt.Sprintf("runbook_url %q is not on the docs site %s", runbook, cfg.SiteURL)
	}
	rel = strings.Trim(path.Clean("/"+rel), "/")
	if rel == "" {
		return fmt.Sprintf("runbook_url %q points to the site root, not a runbook", runbook)
	}
	for _, candidate := range []string{rel + ".md", rel + "/index.md"} {
		if _, err := os.Stat(filepath.Join(cfg.DocsDir, filepath.FromSlash(candidate))); err == nil {
			return ""
		}
	}
	return fmt.Sprintf("runbook_url %q has no page in %s (expected %s.md)", runbook, cfg.DocsDir, rel)
}
