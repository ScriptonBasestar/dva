package cirun

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdmissionSnapshotIsAggregateAndExplicit(t *testing.T) {
	var out bytes.Buffer
	logAdmissionSnapshot(filepath.Join(t.TempDir(), "absent"), "policy", "profile", &out)
	if got := out.String(); !strings.Contains(got, "snapshot running_heavy=0 running_light=0 waiting=0 quarantined=0 other=0") {
		t.Fatalf("unexpected snapshot: %q", got)
	}
}

func TestAdmissionSnapshotUnavailable(t *testing.T) {
	var out bytes.Buffer
	path := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(path, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	logAdmissionSnapshot(path, "policy", "profile", &out)
	if got := out.String(); !strings.Contains(got, "snapshot=unavailable") || strings.Contains(got, "private") {
		t.Fatalf("missing snapshot result: %q", got)
	}
}
