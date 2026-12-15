package cirun

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestAdmissionSnapshotIsAggregateAndExplicit(t *testing.T) {
	var out bytes.Buffer
	logAdmissionSnapshot(context.Background(), filepath.Join(t.TempDir(), "absent"), resourceadmission.Policy{}, "policy", "profile", &out)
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
	logAdmissionSnapshot(context.Background(), path, resourceadmission.Policy{}, "policy", "profile", &out)
	if got := out.String(); !strings.Contains(got, "snapshot=unavailable") || strings.Contains(got, "private") {
		t.Fatalf("missing snapshot result: %q", got)
	}
}

func TestAdmissionSnapshotStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	logAdmissionSnapshot(ctx, filepath.Join(t.TempDir(), "absent"), resourceadmission.Policy{}, "policy", "profile", &out)
	if out.Len() != 0 {
		t.Fatalf("canceled snapshot emitted output: %q", out.String())
	}
}
