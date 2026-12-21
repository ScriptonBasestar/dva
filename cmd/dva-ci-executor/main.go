// Command dva-ci-executor handles a single registered CI queue request.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

var revision = "dev"

// Discovery never contacts a daemon or reads a target binding. Use the same
// restricted search path as a registered request and never disclose paths.
type inventory struct {
	OS       string          `json:"os"`
	Arch     string          `json:"arch"`
	CPUs     int             `json:"cpus"`
	Commands map[string]bool `json:"commands"`
}

func inspect(lookup func(string) (string, error)) inventory {
	commands := make(map[string]bool)
	for _, name := range []string{"git", "docker", "podman", "colima"} {
		_, err := lookup(name)
		commands[name] = err == nil
	}
	return inventory{runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), commands}
}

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
	discover := len(os.Args) == 2 && os.Args[1] == "capabilities"
	if (len(os.Args) != 1 && !discover) || err != nil || userErr != nil {
		os.Exit(2)
	}
	// A registered caller supplies neither a working directory nor an environment.
	// Never inherit alternate Git directories, config overrides or executable paths.
	os.Clearenv()
	if os.Setenv("HOME", account.HomeDir) != nil || os.Setenv("PATH", "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin") != nil {
		os.Exit(2)
	}
	if discover {
		if err := json.NewEncoder(os.Stdout).Encode(inspect(exec.LookPath)); err != nil {
			os.Exit(2)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	err = cirun.ServeCIExecutor(ctx, binary+".json", os.Stdin, os.Stdout)
	cancel()
	if err != nil {
		os.Exit(2)
	}
}
