package cirun

import (
	"os"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestDetachedPreparation(t *testing.T) {
	for _, tc := range []struct {
		name, cmd, check, status string
		direct, skip             bool
	}{
		{"ordered", "touch ready", "test -f ready", "succeeded", false, false},
		{"failure", "exit 7", "exit 33", "failed", false, false},
		{"direct", "exit 7", "true", "succeeded", true, false},
		{"no checks", "true", "exit 33", "skipped", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := t.TempDir()
			first := config.CIStep{Name: "one", Run: tc.check}
			if tc.skip {
				first.Condition = &config.CICondition{Run: `printf '{"selected":false}'`, Timeout: "1s"}
			}
			second := first
			second.Name = "two"
			p := profile(first, second, config.CIStep{Name: "final", Run: "true", DependsOn: []string{"one", "two"}})
			p.QueuePrepare = &tc.cmd
			p.Admission = &config.CIAdmission{Mode: "when-policy-configured", Class: "heavy", Priority: "background", WaitTimeout: "1s"}
			p.FailFast = new(bool)
			// Keep the fixture independent of the host's resource policy and parent run.
			opts := Options{Root: t.TempDir(), StateDir: state, lockDirectory: state, ProfileName: "full", Profile: p, Env: []string{"PATH=" + os.Getenv("PATH")}}
			if !tc.direct {
				opts.Request = &RequestObservation{ID: "test"}
			}
			r, err := Run(t.Context(), opts)
			if r.Status != tc.status || (err != nil) != (tc.status == "failed") {
				t.Fatalf("status=%s steps=%+v err=%v", r.Status, r.Steps, err)
			}
			if len(p.Steps[0].DependsOn) != 0 {
				t.Fatal("mutated resolved profile")
			}
			if tc.direct {
				if len(r.Steps) != 3 {
					t.Fatalf("direct steps=%+v", r.Steps)
				}
				return
			}
			if len(r.Steps) != 4 || r.Steps[0].Name != "queue-prepare" {
				t.Fatalf("steps=%+v", r.Steps)
			}
			if tc.status == "failed" {
				for _, s := range r.Steps[1:] {
					if s.Status != "skipped" {
						t.Fatalf("ran after failure: %+v", s)
					}
				}
			}
		})
	}
}
