//go:build darwin || linux

package cirun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCumulativeIntegratedRange(t *testing.T) {
	f := newTargetFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.Replace(string(data), "queue_policy: latest-pending", "queue_required_policy: cumulative", 1))
	a := f.commit(t, f.dev, "a")
	submit := func(base, head string) QueueRequestRecord {
		f.integrate(t, head)
		return f.recorded(t, IntakeRequest{Dir: f.dev, Head: head, Base: base, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	}
	b := f.commit(t, f.dev, "b")
	first := submit(a, b)
	topic := f.worktree(t, "topic", b)
	c := f.commit(t, topic, "c")
	f.integrate(t, c)
	second := f.recorded(t, IntakeRequest{Dir: topic, Head: c, Base: b, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	f.git(t, f.dev, "merge", "--ff-only", c)
	f.wantReplaced(t, first.ID, second.ID)
	d := f.commit(t, f.dev, "d")
	third := submit(c, d)
	f.wantReplaced(t, second.ID, third.ID)
	if second.Base != a || third.Base != a || third.Head != d {
		t.Fatalf("wrong accumulated range: %s..%s", third.Base, third.Head)
	}
	exact := IntakeRequest{Dir: f.dev, Profile: "full", Head: d, Base: a, Policy: "all", QueueIntent: QueueIntent{QueuePurpose: "required"}}
	expected, refused, err := prepareQueueRequest(t.Context(), exact, nil)
	if err != nil || refused != nil || expected.Key != third.Key {
		t.Fatalf("unexpected key %s vs %s: %v %v", third.Key, expected.Key, refused, err)
	}
	exact.Base = c
	pin := f.recorded(t, exact)
	if pin.Base != c || pin.QueuePolicy != "all" || pin.Key == third.Key {
		t.Fatal("exact request changed")
	}
	e := f.commit(t, f.dev, "not landed")
	exact.Head, exact.Base, exact.Policy = e, d, ""
	if pending := f.recorded(t, exact); pending.Base != d || pending.QueuePolicy != "all" {
		t.Fatal("pre-landing range changed")
	}
}

// Prepare on an empty snapshot, publish the later range, then attempt
// the stale write. This forces the race without a timing-dependent test.
func TestCumulativeOutOfOrder(t *testing.T) {
	for _, tc := range []struct {
		name, common string
		sameHead     bool
	}{{"reverse", "queue_policy: all", false}, {"same head", "queue_supersede_pending: false", true}, {"independent feedback", "queue_base_independent: true", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTargetFixture(t)
			path := filepath.Join(f.dev, "dva.yml")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeTreeFile(t, path, strings.Replace(string(data), "queue_policy: latest-pending", tc.common+"\n      queue_required_policy: cumulative", 1))
			a := f.commit(t, f.dev, "a")
			b := f.commit(t, f.dev, "b")
			c := f.commit(t, f.dev, "c")
			f.integrate(t, c)
			in := IntakeRequest{Dir: f.dev, Profile: "full", Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}
			if tc.sameHead {
				in.Head = c
			} else {
				in.Dir = f.worktree(t, "old-tip", b)
				in.Head, in.CheckDirty = "", true
			}
			stale, refusal, err := f.store.prepareCumulative(t.Context(), in)
			if err != nil || refusal != nil || stale.rangePlan == nil {
				t.Fatalf("unprepared range: %v %v", refusal, err)
			}
			narrow := in
			narrow.Dir, narrow.Head, narrow.Base, narrow.CheckDirty = f.dev, c, b, false
			broken := f
			broken.store = RequestStore{Dir: path} // a regular file
			if res := broken.submit(t, narrow); res.Reason != ReasonStoreError || res.State != RequestError || res.ExitCode != 5 || res.Record != nil {
				t.Fatalf("broken cumulative store: %+v", res)
			}
			old := f.recorded(t, narrow)
			if _, err := f.store.submit(stale, false); !errors.Is(err, errCumulativeChanged) {
				t.Fatalf("stale snapshot: %v", err)
			}
			next := f.recorded(t, in)
			if next.Head != c || next.Base != a || next.Key == old.Key {
				t.Fatalf("wrong range: %s..%s", next.Base, next.Head)
			}
			source := f.record(t, next.ID).Submissions[0]
			if source.RequestedBase != a || (tc.sameHead && source.RequestedHead != c) || (!tc.sameHead && source.RequestedHead != b) {
				t.Fatalf("lost original interval: %+v", source)
			}
			if !tc.sameHead {
				writeTreeFile(t, filepath.Join(in.Dir, "src/input"), "uncommitted")
				wantRefusal(t, f.submit(t, in), ReasonDirtyWorktree)
			}
			f.wantReplaced(t, old.ID, next.ID)
			got := f.store.ResolveSuccessor(t.Context(), old.ID)
			if got == nil || got.ResolvedRequestID != next.ID || got.EffectiveResult != RequestPending || got.Satisfied {
				t.Fatalf("missing range evidence: %+v", got)
			}
			for _, state := range []string{RequestPending, RequestRunning} {
				current := f.record(t, next.ID)
				current.State = state
				if err := f.store.writeRecord(current); err != nil {
					t.Fatal(err)
				}
				res := f.submit(t, narrow)
				if res.Intake != IntakeFinished || res.State != RequestCancelled || res.ExitCode != 1 || res.Record == nil || res.Record.ID != old.ID {
					t.Fatalf("repeat while successor %s: %+v", state, res)
				}
				if rows, err := f.store.List(false); err != nil || len(rows) != 1 || rows[0].ID != next.ID {
					t.Fatalf("unexpected live requests: %v %v", rows, err)
				}
			}
			narrow.Policy = "all"
			if pin := f.recorded(t, narrow); pin.Base != b || pin.QueuePolicy != "all" {
				t.Fatal("exact request was suppressed")
			}
		})
	}
}
