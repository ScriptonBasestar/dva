package skillinstall

import (
	"os"
	"path/filepath"
	"testing"
)

// The claim directory is shared with other producers, so it must stay in the
// state base whichever layout DVA's own state uses.
func TestResolveKeepsClaimsInStateBase(t *testing.T) {
	for name, tc := range map[string]struct {
		existing string
		xdg      bool
		want     string
	}{
		"fresh home":              {want: "sb/dva"},
		"current layout":          {existing: "sb/dva", want: "sb/dva"},
		"earlier layout":          {existing: "dva", want: "dva"},
		"earlier layout, XDG set": {existing: "dva", xdg: true, want: "dva"},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			base := filepath.Join(home, ".local", "state")
			t.Setenv("XDG_STATE_HOME", "")
			if tc.xdg {
				base = t.TempDir()
				t.Setenv("XDG_STATE_HOME", base)
			}
			if tc.existing != "" {
				if err := os.MkdirAll(filepath.Join(base, filepath.FromSlash(tc.existing)), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			options, _, err := resolve(Options{
				Scope:       ScopeUser,
				Runtimes:    []Runtime{RuntimeClaudeCode},
				HomeDir:     home,
				ProjectRoot: t.TempDir(),
			})
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(base, filepath.FromSlash(tc.want)); options.StateRoot != want {
				t.Errorf("state root = %s, want %s", options.StateRoot, want)
			}
			if options.ClaimRoot != base {
				t.Errorf("claim root = %s, want %s", options.ClaimRoot, base)
			}
		})
	}
}
