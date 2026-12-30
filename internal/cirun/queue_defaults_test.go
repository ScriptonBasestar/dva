//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"strings"
	"testing"
)

func TestQueueDefaultPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, purpose, settings, policy string
		implicit, latest                bool
	}{
		{"required", "required", "", "", false, true},
		{"current", "required", "", "", true, true},
		{"optional", "optional", "", "", false, true},
		{"verification", "required", "purpose: verification", "", false, true},
		{"integration", "optional", "purpose: integration", "", false, true},
		{"keep", "required", "", "all", false, false},
		{"keep-optional", "optional", "", "all", false, false},
		{"profile", "required", "queue_required_policy: all", "", false, false},
		{"common", "required", "queue_policy: all", "", false, false},
		{"legacy", "required", "queue_supersede_pending: false", "", false, false},
		{"specific", "required", "queue_required_policy: all", "latest-pending", false, true},
		{"user", "user", "", "", false, false},
		{"release", "required", "purpose: release", "", false, false},
		{"optional-release", "optional", "purpose: release", "", false, false},
		{"no-expiry", "optional", "purpose: feedback\n      queue_expire_after: 1h", "all", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      "+tc.settings+"\n", 1)
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			in := IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: tc.purpose}, Policy: tc.policy, CheckDirty: true}
			var first string
			for _, label := range []string{"one", "two"} {
				writeTreeFile(t, f.root+"/input", label)
				commitIntakeFixture(t, f.root, label)
				if !tc.implicit {
					in.Head = headOf(t, f.root)
				}
				result := f.submit(t, in)
				r := result.Record
				if r == nil || r.QueuePurpose != tc.purpose || r.replacementEnabled() != tc.latest || (r.QueuePolicy == "latest-pending") != tc.latest || r.QueueExpireAfter != "" {
					t.Fatalf("intake: %+v, record: %+v", result, r)
				}
				if first == "" {
					first = r.ID
					continue
				}
				old, err := f.store.Get(first)
				if err != nil || tc.latest && old.ReplacementID() != r.ID || !tc.latest && old.State != RequestPending {
					t.Fatalf("prior: %+v %v", old, err)
				}
			}
		})
	}
}
