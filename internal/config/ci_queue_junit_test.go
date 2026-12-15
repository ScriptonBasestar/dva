package config

import (
	"slices"
	"strings"
	"testing"
)

func TestQueueJUnitPaths(t *testing.T) {
	p := CIProfile{MaxParallel: 1, Timeout: "1m", Steps: []CIStep{{Name: "unit", Run: "true"}}, QueueJUnit: []string{"build/test-results/test/TEST-org.example.Suite.xml"}}
	if err := validateCIProfile("check", p); err != nil {
		t.Fatal(err)
	}
	if got := mergeCIProfile(p, CIProfile{Description: "override"}); !slices.Equal(got.QueueJUnit, p.QueueJUnit) {
		t.Fatal("lost paths")
	}
	if got := mergeCIProfile(p, CIProfile{QueueJUnit: []string{}}); len(got.QueueJUnit) != 0 {
		t.Fatal("cannot clear paths")
	}
	for _, paths := range [][]string{{"../a.xml"}, {"/a.xml"}, {"x//a.xml"}, {"a.xml", "a.xml"}, {"*.xml"}, {"a.txt"}, {".git/a.xml"}, {strings.Repeat("x", 513) + ".xml"}, make([]string, 33)} {
		p.QueueJUnit = paths
		if err := validateCIProfile("check", p); err == nil {
			t.Errorf("accepted %q", paths)
		}
	}
}
