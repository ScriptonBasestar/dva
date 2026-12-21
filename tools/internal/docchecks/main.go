package main

import (
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/tools/internal/changelogcheck"
	"github.com/ScriptonBasestar/dva/tools/internal/cilabels"
	"github.com/ScriptonBasestar/dva/tools/internal/ciparity"
	"github.com/ScriptonBasestar/dva/tools/internal/flowcheck"
	"github.com/ScriptonBasestar/dva/tools/internal/planprogress"
	"github.com/ScriptonBasestar/dva/tools/internal/yamlcheck"
)

type check struct {
	name string
	run  func(string) int
	path string
}

func main() {
	os.Exit(run([]check{
		{"cilabels", cilabels.Run, "."},
		{"flowcheck", flowcheck.Run, "."},
		{"planprogress", planprogress.Run, "."},
		{"yamlcheck", yamlcheck.Run, "USAGE.md"},
		{"changelogcheck", changelogcheck.Run, "."},
		{"ciparity", ciparity.Run, "."},
	}))
}

func run(checks []check) int {
	for _, c := range checks {
		fmt.Println("Running", c.name)
		if code := c.run(c.path); code != 0 {
			return code
		}
	}
	return 0
}
