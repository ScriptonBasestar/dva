// Command cientrymonitor produces one redacted MON-001 observation per checkout.
package main

import (
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/internal/cientrymonitor"
)

func main() {
	if err := cientrymonitor.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, "dva"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
