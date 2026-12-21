package main

import "testing"

func TestRunStopsOnFirstFailure(t *testing.T) {
	var order string
	record := func(path string) int {
		order += path
		if path == "b" {
			return 2
		}
		return 0
	}
	code := run([]check{{"first", record, "a"}, {"failed", record, "b"}, {"unreachable", record, "c"}})
	if code != 2 || order != "ab" {
		t.Fatalf("exit %d, order %q; want 2, ab", code, order)
	}
}
