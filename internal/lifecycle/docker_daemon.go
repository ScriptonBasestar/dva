package lifecycle

import (
	"context"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/dockerprobe"
)

// DockerDaemonReachable uses the same bounded probe as the async queue.
func DockerDaemonReachable(env *config.Environment) bool {
	var vars []string
	if env != nil {
		vars = env.EnvSlice()
	}
	return dockerprobe.Reachable(context.Background(), vars)
}

// DockerDaemonError reports that a compose command failed while the Docker daemon was
// unreachable.
//
// It exists so the lifecycle path stops relaying docker's raw stderr followed by a bare
// exit status. DVA already recognises this condition in `dva doctor`, but reaching it
// takes knowing to run doctor first and knowing to pass --strict, because a failing
// built-in check is advisory by default; nothing at the failure point said so. The
// failure is where that answer is worth the most, so it is given there.
//
// Mirrors ComposeConfigError's cause-wrapping shape (Error/Unwrap).
type DockerDaemonError struct {
	// Op is the compose subcommand that failed: up, down, stop, rm.
	Op    string
	cause error
}

func (e *DockerDaemonError) Error() string {
	op := e.Op
	if op == "" {
		op = "<command>"
	}
	msg := "Docker daemon is not reachable, so `docker compose " + op + "` could not run"
	msg += "\n       → start Docker Desktop, colima, or dockerd; if DOCKER_HOST is set, check it points at a live socket"
	msg += "\n       → re-check with: dva doctor   (`dva doctor --strict && dva up` stops before this failure)"
	return msg
}

func (e *DockerDaemonError) Unwrap() error { return e.cause }
