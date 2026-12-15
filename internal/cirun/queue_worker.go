package cirun

import (
	"os"
	"runtime"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// QueueWorker is observational metadata for a queue drain's running decision.
// It does not grant authority or establish a scheduler's identity.
type QueueWorker struct {
	Kind             string `json:"kind"`
	Host             string `json:"host,omitempty"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	ExecutorVersion  string `json:"executor_version"`
	ExecutorRevision string `json:"executor_revision"`
	Attempt          int    `json:"attempt"`
}

func currentQueueWorker(attempt int) *QueueWorker {
	host, _ := os.Hostname()
	revision := config.ResolvedCommit()
	return &QueueWorker{
		Kind:             "dva_drain",
		Host:             host,
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		ExecutorVersion:  config.Version,
		ExecutorRevision: revision.Value,
		Attempt:          attempt,
	}
}
