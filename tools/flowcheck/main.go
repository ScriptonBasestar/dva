package main

import (
	"os"

	"github.com/ScriptonBasestar/dva/tools/internal/flowcheck"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	os.Exit(flowcheck.Run(root))
}
