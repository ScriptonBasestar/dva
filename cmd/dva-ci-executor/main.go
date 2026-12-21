// Command dva-ci-executor handles a single registered CI queue request.
package main

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

var revision = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println("dva-ci-executor", revision)
		return
	}
	for _, k := range []string{"DVA_FILE", "DVA_CI_PARENT_RUN", "DVA_RESOURCE_SUPERVISED"} {
		if os.Getenv(k) != "" {
			os.Exit(2)
		}
	}
	binary, err := os.Executable()
	account, userErr := user.Current()
	if len(os.Args) != 1 || err != nil || userErr != nil {
		os.Exit(2)
	}
	// A registered caller supplies neither a working directory nor an environment.
	// Never inherit alternate Git directories, config overrides or executable paths.
	os.Clearenv()
	if os.Setenv("HOME", account.HomeDir) != nil || os.Setenv("PATH", "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin") != nil {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = cirun.ServeCIExecutor(ctx, binary+".json", os.Stdin, os.Stdout)
	cancel()
	if err != nil {
		os.Exit(2)
	}
}
