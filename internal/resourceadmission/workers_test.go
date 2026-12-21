package resourceadmission

import (
	"slices"
	"strings"
	"testing"
)

func TestWorkerCapsRespectSmallerAndUnknownValues(t *testing.T) {
	env := CapWorkerEnvironment([]string{"CARGO_BUILD_JOBS=4", "GOMAXPROCS=1", "RUST_TEST_THREADS=unknown", "GOFLAGS=-p=8"}, 2)
	joined := strings.Join(env, "\n")
	for _, want := range []string{"CARGO_BUILD_JOBS=2", "GOMAXPROCS=1", "RUST_TEST_THREADS=unknown", "GOFLAGS=-p=8", "PYTEST_MAX_WORKERS=2"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %s in %s", want, joined)
		}
	}
}

func TestXdistAutoWorkersOnlyClampExplicitCounts(t *testing.T) {
	const prefix = "PYTEST_XDIST_AUTO_NUM_WORKERS="
	for before, want := range map[string]string{"4": "2", "1": "1", "auto": "auto", "": ""} {
		if got := CapWorkerEnvironment([]string{prefix + before}, 2); !slices.Contains(got, prefix+want) {
			t.Errorf("xdist %q: got %v, want %q", before, got, want)
		}
	}
	for _, entry := range CapWorkerEnvironment(nil, 2) {
		if strings.HasPrefix(entry, prefix) {
			t.Fatalf("unexpected xdist override: %s", entry)
		}
	}
}
