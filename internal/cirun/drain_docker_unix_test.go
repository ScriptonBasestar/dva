//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestDrainDockerPrerequisite(t *testing.T) {
	bin := t.TempDir()
	probe := filepath.Join(bin, "docker")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\n[ \"$*\" = info ] && [ \"$DAEMON_READY\" = yes ]\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("DAEMON_READY", "no")
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_requires_docker: true\n", 1)
	d := newDrainFixtureWith(t, map[string]string{config.FileName: spec})
	d.stubRun(t, "succeeded", false)
	doc := d.drain(t, t.Context())
	if doc.State != DrainDeferred || doc.HoldReasons["docker_unavailable"] != 1 || d.runCalls != 0 {
		t.Fatalf("held: %+v, runs %d", doc, d.runCalls)
	}
	if r := d.record(t); r.State != RequestPending || r.Attempts != 0 {
		t.Fatalf("record after hold: %+v", r)
	}
	for _, entry := range d.treeEntries(t) {
		if entry.IsDir() {
			t.Fatalf("retained tree: %s", entry.Name())
		}
	}
	t.Setenv("DAEMON_READY", "yes")
	doc = d.drain(t, t.Context())
	if d.runCalls != 1 || d.record(t).State != RequestPass {
		t.Fatalf("after recovery: %+v, runs %d", doc, d.runCalls)
	}
}
