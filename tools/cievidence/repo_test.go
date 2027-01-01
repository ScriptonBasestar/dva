package main

import (
	"strings"
	"testing"
)

func TestFoldMatchesEqualFold(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"Makefile", "mAKEFILE", true},
		{"k", "\u212a", true}, // KELVIN SIGN
		{"K", "\u212a", true},
		{"s", "\u017f", true}, // LATIN SMALL LETTER LONG S
		{"\u03c3", "\u03c2", true},
		{"go.mod", "go.sum", false},
		{"ss", "\u00df", false}, // simple folding does not expand sharp s
		{"", "a", false},
	} {
		if got := fold(tc.a) == fold(tc.b); got != tc.same {
			t.Errorf("fold(%q) == fold(%q) is %v, want %v", tc.a, tc.b, got, tc.same)
		}
		if got := strings.EqualFold(tc.a, tc.b); got != tc.same {
			t.Errorf("strings.EqualFold(%q, %q) is %v, want %v", tc.a, tc.b, got, tc.same)
		}
	}
}

func TestPlainPaths(t *testing.T) {
	for _, tc := range []struct {
		name   string
		values []string
		want   bool
	}{
		{"allowed characters", []string{".ce/", ".github/workflows/ci.yml", "tools/a_b-C9/"}, true},
		{"empty value", []string{""}, false},
		{"space", []string{"a b"}, false},
		{"semicolon", []string{"a;b"}, false},
		{"kelvin sign", []string{"ma\u212aefile"}, false},
		{"trailing newline", []string{"go.mod\n"}, false},
		{"one bad value after a good one", []string{"go.mod", "caf\u00e9"}, false},
	} {
		if got := plainPaths(tc.values); got != tc.want {
			t.Errorf("%s: plainPaths(%q) = %v, want %v", tc.name, tc.values, got, tc.want)
		}
	}
}

func TestProtected(t *testing.T) {
	entries := []string{".ce/", "Makefile", "tools/cievidence/"}
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"Makefile", true},
		{"makefile", true},
		{"Ma\u212aefile", true},
		{".ce/readiness/check", true},
		{".CE/readiness/check", true},
		{"tools/CIevidence/main.go", true},
		{"Makefile.bak", false},
		{"sub/Makefile", false},
		{"Makefile/x", false}, // an entry without "/" is an exact path
		{".ce", false},        // an entry with "/" covers only what is under it
		{".cex/a", false},
		{"tools/cievidence2/main.go", false},
		{"internal/config/config.go", false},
	} {
		if got := protected(tc.path, entries); got != tc.want {
			t.Errorf("protected(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
	if protected("Makefile", nil) {
		t.Error("an empty list protected a path")
	}
}
