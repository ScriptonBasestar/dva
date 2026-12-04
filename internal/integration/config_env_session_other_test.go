//go:build integration && !unix

package integration

import "os/exec"

// Non-Unix targets have no POSIX controlling-terminal session to detach.
func isolateSOPSFixtureTerminal(*exec.Cmd) {}
