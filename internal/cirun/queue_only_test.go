//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestQueueOnlyAcceptsPinnedRequest(t *testing.T) {
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_only: true\n      queue_base_required: true\n", 1)
	f := newIntakeFixture(t, map[string]string{config.FileName: spec})
	head := headOf(t, f.root)
	wantRefusal(t, f.submit(t, IntakeRequest{Head: head}), ReasonInvalidRequest)
	result := f.submit(t, IntakeRequest{Head: head, Base: head, Policy: "all"})
	if result.Record == nil || result.Record.Head != head || result.Record.Base != head {
		t.Fatalf("pinned request: %+v", result)
	}
	rec := *result.Record
	dc, _, skip := readDrainConfig(t.Context(), rec, drainTree(t, rec), drainTestPolicy())
	if skip != nil || !dc.opts.Profile.QueueOnly {
		t.Fatalf("queue_only lost at drain: %v", skip)
	}
}
