package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/tools/internal/agentdenygen"
)

func main() {
	root := flag.String("root", ".", "repo root")
	flag.Parse()
	if err := agentdenygen.Generate(*root); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
