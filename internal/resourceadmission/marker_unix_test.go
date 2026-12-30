//go:build darwin || linux

package resourceadmission

import (
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
)

func TestRejectReplacedMarkerDirectory(t *testing.T) {
	dir := t.TempDir()
	fifo, link := filepath.Join(dir, "fifo"), filepath.Join(dir, "link")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{fifo, link} {
		s := intervalStats{leader: 10, workerDir: path, node: NodeObservation{Runner: "jest"}}
		s.scanWorkers(map[processKey]float64{{10, 100}: 0}, nil, markedChild)
		if s.nodeResult("").Missing != "marker_scan_incomplete" {
			t.Fatal(s.node)
		}
	}
}

func TestOutsideWorkerRequiresMarkerAndParent(t *testing.T) {
	dir := t.TempDir()
	s := intervalStats{workerDir: dir, leader: 10}
	root := processKey{10, 100}
	member := processKey{11, 101}
	for _, name := range []string{"11", "12", "13", "012", "other"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	current := map[processKey]float64{root: 0, member: 1}
	verify := func(pid int, ancestor processKey) bool {
		if ancestor != root || pid == 11 {
			t.Fatal(pid, ancestor)
		}
		return pid == 12
	}
	if _, got := s.scanWorkers(current, []processKey{member}, verify); got != 1 {
		t.Fatal(got)
	}
	if _, got := s.scanWorkers(nil, nil, verify); got != 0 {
		t.Fatal(got)
	}
}
