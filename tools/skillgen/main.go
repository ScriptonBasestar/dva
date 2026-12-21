package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/tools/internal/skillgen"
)

func main() {
	root := flag.String("root", ".", "repo root (skills/ and _targets.yaml live here)")
	flag.Parse()
	if err := skillgen.Generate(*root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
