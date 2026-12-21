package main

import (
	"flag"
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/tools/internal/yamlcheck"
)

func main() {
	targetFile := flag.String("file", "USAGE.md", "Markdown file to scan for annotated YAML examples")
	flag.Parse()

	// If a positional argument is provided, resolve repo root or target
	if flag.NArg() > 0 {
		arg := flag.Arg(0)
		fi, err := os.Stat(arg)
		if err == nil && fi.IsDir() {
			*targetFile = filepath.Join(arg, "USAGE.md")
		} else {
			*targetFile = arg
		}
	}

	os.Exit(yamlcheck.Run(*targetFile))
}
