package config

import "testing"

func TestEffectiveCIKind(t *testing.T) {
	cases := []struct {
		name, declared, wantKind, wantSource string
	}{
		{"dev", "", "dev", "name"},
		{"integrate", "", "integration", "name"},
		{"full", "", "full", "name"},
		{"audit", "", "full", "name"},
		{"commit", "", "commit", "name"},
		{"push", "", "push", "name"},
		{"smoke", "", "", ""},
		{"commit", "lint", "lint", "project"},
		{"dev", "unit", "unit", "project"},
	}
	for _, tc := range cases {
		kind, source := EffectiveCIKind(tc.name, CIProfile{Kind: tc.declared})
		if kind != tc.wantKind || source != tc.wantSource {
			t.Errorf("EffectiveCIKind(%q, kind %q) = %q, %q; want %q, %q", tc.name, tc.declared, kind, source, tc.wantKind, tc.wantSource)
		}
	}
}
