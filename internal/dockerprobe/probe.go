// Package dockerprobe checks daemon availability without starting containers.
package dockerprobe

import (
	"context"
	"os/exec"
	"time"
)

// Reachable reports whether docker info succeeds within five seconds.
// A nil environment inherits the caller's settings. Discard daemon inventory.
func Reachable(parent context.Context, env []string) bool {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "info")
	cmd.Env = env
	return cmd.Run() == nil
}
