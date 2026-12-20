// Command alertlint checks Prometheus rule files: alertlint [-site URL] [-docs DIR] FILE...
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Miguel-Herrero/recadia/tools/alertlint"
)

func main() {
	var cfg alertlint.Config
	flag.StringVar(&cfg.SiteURL, "site", "https://miguel-herrero.github.io/recadia/", "published docs site")
	flag.StringVar(&cfg.DocsDir, "docs", "docs", "docs directory")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: alertlint [-site URL] [-docs DIR] FILE...")
		os.Exit(2)
	}
	failed := false
	for _, f := range flag.Args() {
		problems, err := alertlint.File(cfg, f)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		for _, p := range problems {
			fmt.Println(p)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
