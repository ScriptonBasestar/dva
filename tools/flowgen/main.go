package main

import (
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/tools/internal/flowgen"
)

func main() {

	if err := flowgen.Generate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
