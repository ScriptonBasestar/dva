package resourceadmission

import (
	"slices"
	"strings"
	"testing"
)

func TestWorkerCapsRespectSmallerAndUnknownValues(t *testing.T) {
	env := CapWorkerEnvironment([]string{"CARGO_BUILD_JOBS=4", "GOMAXPROCS=1", "RUST_TEST_THREADS=unknown", "GOFLAGS=-p=8"}, 2)
	joined := strings.Join(env, "\n")
	for _, want := range []string{"CARGO_BUILD_JOBS=2", "GOMAXPROCS=1", "RUST_TEST_THREADS=unknown", "GOFLAGS=-p=2", "PYTEST_MAX_WORKERS=2"} {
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

func TestBoundGoFlags(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		jobs     int
	}{
		{"-mod=readonly -p=4", "-mod=readonly -p=2", 2},
		{"-p=8  -p=1", "-p=2  -p=1", 1},
		{"'-ldflags=-s -p=8'\t'--p=0x4'", "'-ldflags=-s -p=8'\t'--p=2'", 2},
		{"-p=bad", "-p=bad", 0},
		{"-p=4 'broken", "-p=4 'broken", 0},
		{"-p=1 -tags=demo", "-p=1 -tags=demo", 1},
	} {
		if got, n := GoFlags(tc.in, 2); got != tc.want || n != tc.jobs {
			t.Fatalf("%q -> %q %d", tc.in, got, n)
		}
	}
}
