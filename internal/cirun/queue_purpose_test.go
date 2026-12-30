//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReplacementRetentionReason(t *testing.T) {
	joins := uint64(0)
	joined := uint64(1)
	base := QueueRequestRecord{State: RequestPending, UID: os.Getuid(),
		RequestedAt: time.Now(), LiveJoins: &joins,
		QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "series"}}
	cases := []struct {
		name, want string
		change     func(*QueueRequestRecord)
	}{
		{"pair still required", "requires_pair_verification", func(*QueueRequestRecord) {}},
		{"required", "protected_purpose", func(r *QueueRequestRecord) { r.QueuePurpose = "required" }},
		{"unknown joins", "join_history_unknown", func(r *QueueRequestRecord) { r.LiveJoins = nil }},
		{"joined", "joined_request", func(r *QueueRequestRecord) { r.LiveJoins = &joined }},
		{"not enabled", "replacement_not_enabled", func(r *QueueRequestRecord) { r.QueueSeries = "" }},
		{"different owner", "different_owner", func(r *QueueRequestRecord) { r.UID = os.Getuid() + 1 }},
		{"attempted", "execution_or_hold_history", func(r *QueueRequestRecord) { r.Attempts = 1 }},
		{"other hold", "execution_or_hold_history", func(r *QueueRequestRecord) { r.DrainAttempts = []DrainAttempt{{Reason: "load"}} }},
		{"series CPU hold", "requires_pair_verification", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}, {PreclaimHold: holdCPULoad}}
		}},
		{"series swap hold", "requires_pair_verification", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdSwap}, {Reason: "swap used 3 bytes is not below 2"}}
		}},
		{"latest resource holds", "requires_pair_verification", func(r *QueueRequestRecord) {
			r.QueueSeries = ""
			r.QueuePolicy = "latest-pending"
			r.SupersedeBranch = "refs/heads/develop"
			r.DrainAttempts = []DrainAttempt{
				{Reason: "swap used 12884901888 bytes is not below 12884901888"},
				{PreclaimHold: holdCPULoad},
				{PreclaimHold: holdSwap},
				{PreclaimHold: holdPressure},
			}
		}},
		{"latest vague swap", "execution_or_hold_history", func(r *QueueRequestRecord) {
			r.QueueSeries = ""
			r.QueuePolicy = "latest-pending"
			r.SupersedeBranch = "refs/heads/develop"
			r.DrainAttempts = []DrainAttempt{{Reason: "swap used lots"}}
		}},
		{"latest swap with worker", "execution_or_hold_history", func(r *QueueRequestRecord) {
			r.QueueSeries = ""
			r.QueuePolicy = "latest-pending"
			r.SupersedeBranch = "refs/heads/develop"
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdSwap, Worker: &QueueWorker{}}}
		}},
		{"series mixed holds", "execution_or_hold_history", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}, {Reason: reasonYieldFit}}
		}},
		{"series CPU with worker", "execution_or_hold_history", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad, Worker: &QueueWorker{}}}
		}},
		{"series focus", "requires_pair_verification", func(r *QueueRequestRecord) { r.DrainAttempts = []DrainAttempt{{Reason: focusHoldReason}} }},
		{"optional branch focus", "requires_pair_verification", func(r *QueueRequestRecord) {
			r.QueueSeries = ""
			r.SupersedeBranch = "refs/heads/develop"
			r.DrainAttempts = []DrainAttempt{{Reason: focusHoldReason}}
		}},
		{"unspecified branch focus", "execution_or_hold_history", func(r *QueueRequestRecord) {
			r.QueuePurpose = ""
			r.QueueSeries = ""
			r.SupersedeBranch = "topic"
			r.DrainAttempts = []DrainAttempt{{Reason: focusHoldReason}}
		}},
		{"terminal", "", func(r *QueueRequestRecord) { r.State = RequestCancelled }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			tc.change(&r)
			if got := r.ReplacementRetentionReason(); got != tc.want {
				t.Fatalf("reason = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFocusHoldRequiresOptionalSuccessor(t *testing.T) {
	older := QueueRequestRecord{SupersedeBranch: "refs/heads/develop", QueueIntent: QueueIntent{QueuePurpose: "optional"},
		DrainAttempts: []DrainAttempt{{Reason: focusHoldReason}}}
	newer := QueueRequestRecord{SupersedeBranch: older.SupersedeBranch}
	if older.sameReplacementScope(newer) {
		t.Fatal("unclassified successor replaced held optional feedback")
	}
}

func TestLatestDevelopFeedback(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      purpose: feedback\n      queue_supersede_pending: true\n", 1)
	for _, mode := range []string{"branch-pending", "branch-running", "series-running"} {
		t.Run(mode, func(t *testing.T) {
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			if err := runGit(f.root, "branch", "-M", "develop"); err != nil {
				t.Fatal(err)
			}
			var ids []string
			for i, label := range []string{"one", "two", "three", "four", "five"} {
				writeTreeFile(t, filepath.Join(f.root, "src/input"), label)
				commitIntakeFixture(t, f.root, label)
				in := IntakeRequest{CheckDirty: true, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
				if mode == "series-running" {
					in.Head, in.QueueSeries = headOf(t, f.root), "develop.web"
				}
				res := f.submit(t, in)
				if res.Intake != IntakeRecorded || res.Detail != "" {
					t.Fatalf("enqueue %s: %+v", label, res)
				}
				id := res.Record.ID
				ids = append(ids, id)
				if i == 0 && mode != "branch-pending" {
					if _, err := f.store.markRunning(id, "lease", drainNote{}, time.Now()); err != nil {
						t.Fatal(err)
					}
				} else if i < 4 {
					if err := f.store.noteAttempt(id, legacyBoundaryExample, drainNote{}, time.Now()); err != nil {
						t.Fatal(err)
					}
					if err := f.store.noteAttempt(id, focusHoldReason, drainNote{}, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
			}
			for i, id := range ids {
				got, err := f.store.Get(id)
				if err != nil {
					t.Fatal(err)
				}
				switch {
				case i == 0 && mode != "branch-pending":
					if got.State != RequestRunning || got.LeaseClaim != "lease" {
						t.Fatalf("changed running request: %+v", got)
					}
				case i == 4:
					if got.State != RequestPending {
						t.Fatalf("lost pending request: %+v", got)
					}
				default:
					if got.State != RequestCancelled || got.ReplacementID() != ids[i+1] {
						t.Fatalf("missing successor at %d: %+v", i, got)
					}
				}
			}
		})
	}
}

func TestQueuePurpose(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      purpose: feedback\n      queue_supersede_pending: true\n      queue_expire_after: 1h\n", 1)
	for _, purpose := range []string{"required", "user"} {
		t.Run(purpose, func(t *testing.T) {
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			got := f.submit(t, IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: purpose}, Policy: "all", CheckDirty: true})
			if got.Record == nil || got.Record.QueuePurpose != purpose || got.Record.SupersedeBranch != "" || got.Record.QueueExpireAfter != "" {
				t.Fatalf("protected request: %+v", got)
			}
		})
	}
	for _, mode := range []string{"replace", "focus", "held", "different", "joined", "pinned", "dirty"} {
		t.Run(mode, func(t *testing.T) {
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			in := IntakeRequest{Head: headOf(t, f.root), QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "web.1"}}
			if mode == "pinned" {
				in.QueueSeries = ""
			}
			old := f.submit(t, in)
			if old.Intake != IntakeRecorded {
				t.Fatalf("initial: %+v", old)
			}
			if mode == "focus" || mode == "held" {
				reason := "held"
				if mode == "focus" {
					reason = focusHoldReason
				}
				if err := f.store.noteAttempt(old.Record.ID, reason, drainNote{}, old.Record.RequestedAt); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "joined" {
				joined := f.submit(t, IntakeRequest{Head: in.Head, QueueIntent: QueueIntent{QueuePurpose: "required"}})
				if joined.Intake != IntakeLive {
					t.Fatalf("join: %+v", joined)
				}
			}
			other := filepath.Join(t.TempDir(), "linked")
			if err := runGit(f.root, "worktree", "add", "--detach", other, "HEAD"); err != nil {
				t.Fatal(err)
			}
			writeTreeFile(t, filepath.Join(other, "src/input"), "two\n")
			commitIntakeFixture(t, other, "second")
			in.Dir, in.Head, in.QueueSeries = other, headOf(t, other), "web.1"
			if mode == "different" {
				in.QueueSeries = "web.2"
			}
			if mode == "dirty" {
				// The pinned commit supplies the config and the key, not these files.
				writeTreeFile(t, filepath.Join(other, "src/input"), "three\n")
			}
			next := f.submit(t, in)
			got, err := f.store.Get(old.Record.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "replace" || mode == "focus" || mode == "dirty" {
				if next.Intake != IntakeRecorded || next.Detail != "" {
					t.Fatalf("next: %+v", next)
				}
				if got.State != RequestCancelled || got.Reason != "superseded" || got.SupersededBy != next.Record.ID || got.ReplacementID() != next.Record.ID {
					t.Fatalf("not replaced: %+v", got)
				}
			} else {
				wantRefusal(t, next, "repository_pending_limit")
				if got.State != RequestPending {
					t.Fatalf("not protected: %+v", got)
				}
			}
		})
	}
}

func TestSupersededReplay(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_allow_series: true\n", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
	in := IntakeRequest{Head: headOf(t, f.root), QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "develop.full"}}
	first := f.submit(t, in)
	if first.Intake != IntakeRecorded {
		t.Fatalf("initial submit: %+v", first)
	}
	for _, label := range []string{"second", "third"} {
		writeTreeFile(t, filepath.Join(f.root, "src/input"), label)
		commitIntakeFixture(t, f.root, label)
		next := in
		next.Head = headOf(t, f.root)
		if got := f.submit(t, next); got.Intake != IntakeRecorded {
			t.Fatalf("replacement: %+v", got)
		}
	}
	// Replay the old execution input directly, as another worktree at that commit would.
	replay := *first.Record
	replay.ID = ""
	got, err := f.store.submitObserved(replay, false, QueueSubmission{})
	if err != nil || got.Outcome != submitFinished || got.Record.ID != first.Record.ID ||
		got.Record.State != RequestCancelled || intakeResult(got).ExitCode != 1 {
		t.Fatalf("replay: %+v, %v", got, err)
	}
	rows, err := f.store.List(true)
	if err != nil || len(rows) != 3 {
		t.Fatalf("unexpected records: %d, %v", len(rows), err)
	}
	rows[2].State = RequestRunning
	if supersededReplay(rows, replay) == nil {
		t.Fatal("lost running successor")
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.State = RequestPass },
		func(r *QueueRequestRecord) { r.QueueSeries = "other" },
		func(r *QueueRequestRecord) { r.Base = "different" },
		func(r *QueueRequestRecord) { r.EnvFiles = []RequestEnvFile{{Location: "other"}} },
	} {
		cp := slices.Clone(rows)
		change(&cp[2])
		if supersededReplay(cp, replay) != nil {
			t.Fatal("suppressed without a matching live chain")
		}
	}
	rows[0].SupersededBy = ""
	if supersededReplay(rows, replay) != nil {
		t.Fatal("used display text for suppression")
	}
	replay.QueueIntent = QueueIntent{QueuePurpose: "required"}
	if got, err := f.store.submitObserved(replay, false, QueueSubmission{}); err != nil || got.Outcome != submitRecorded {
		t.Fatalf("required request suppressed: %+v, %v", got, err)
	}
}

func TestExplicitSeriesSharesOriginalProfile(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_allow_series: true\n", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
	in := IntakeRequest{Head: headOf(t, f.root), QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "develop.full"}}
	first := f.submit(t, in)
	if first.Intake != IntakeRecorded || first.Record.SupersedeBranch != "" {
		t.Fatalf("series: %+v", first)
	}
	repeated := f.submit(t, in)
	if repeated.Intake != IntakeLive || repeated.Record.ID != first.Record.ID || *repeated.Record.LiveJoins != 0 {
		t.Fatalf("repeat: %+v", repeated)
	}
	if err := f.store.noteUnclaimed(first.Record.ID, "load", drainNote{preclaimHold: holdCPULoad}, time.Now()); err != nil {
		t.Fatal(err)
	}
	held, err := f.store.Get(first.Record.ID)
	if err != nil || held.unjoinedBeforeClaim() || held.pruneBlocker() != "" {
		t.Fatalf("CPU hold should affect strict history but not optional pruning: %+v %v", held, err)
	}
	writeTreeFile(t, filepath.Join(f.root, "src/input"), "second")
	commitIntakeFixture(t, f.root, "second")
	in.Head = headOf(t, f.root)
	second := f.submit(t, in)
	old, err := f.store.Get(first.Record.ID)
	if err != nil || second.Intake != IntakeRecorded || old.State != RequestCancelled || old.ReplacementID() != second.Record.ID {
		t.Fatalf("replacement: %+v %+v %v", second, old, err)
	}
	joined := f.submit(t, IntakeRequest{Head: in.Head, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	if joined.Intake != IntakeLive || joined.Record.ID != second.Record.ID || *joined.Record.LiveJoins != 1 {
		t.Fatalf("required join: %+v", joined)
	}
	writeTreeFile(t, filepath.Join(f.root, "src/input"), "third")
	commitIntakeFixture(t, f.root, "third")
	plain := f.submit(t, IntakeRequest{CheckDirty: true})
	if plain.Intake != IntakeRecorded || plain.Record.replacementEnabled() {
		t.Fatalf("implicit replacement enabled: %+v", plain)
	}
}

func TestConcurrentSeriesIntake(t *testing.T) {
	for _, other := range []QueueIntent{{QueuePurpose: "optional", QueueSeries: "develop.web"},
		{QueuePurpose: "optional", QueueSeries: "another"}, {QueuePurpose: "required"}, {QueuePurpose: "user"}, {}} {
		s := newTestStore(t)
		series := QueueIntent{QueuePurpose: "optional", QueueSeries: "develop.web"}
		start := make(chan struct{})
		results := make(chan submitResult, 2)
		for _, intent := range []QueueIntent{series, other} {
			go func() {
				r := testRecord("shared")
				r.QueueIntent = intent
				<-start
				got, err := s.submit(r, false)
				if err != nil {
					t.Error(err)
				}
				results <- got
			}()
		}
		close(start)
		a, b := <-results, <-results
		records, err := s.List(false)
		if err != nil || len(records) != 1 || a.Record.ID != records[0].ID || b.Record.ID != records[0].ID {
			t.Fatalf("intent %+v: %+v %v", other, records, err)
		}
		want := uint64(1)
		if other == series {
			want = 0
		}
		if joins := records[0].LiveJoins; joins == nil || *joins != want {
			t.Fatalf("intent %+v: joins %v, want %d", other, joins, want)
		}
	}
}

func TestInvalidQueueSeries(t *testing.T) {
	q := QueueIntent{QueuePurpose: "optional", QueueSeries: "web"}
	if q.validate(false, false, false, true) == nil || q.validate(true, true, false, true) == nil ||
		q.validate(true, false, true, true) == nil || q.validate(true, false, false, false) == nil {
		t.Fatal("unsafe series accepted")
	}
	for _, bad := range []QueueIntent{{QueuePurpose: "typo"}, {QueuePurpose: "required", QueueSeries: "web"}, {QueuePurpose: "optional", QueueSeries: "../bad"}} {
		if bad.validate(true, false, false, true) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestQueueReplacementID(t *testing.T) {
	const id = "20261215T000000Z-11111111"
	r := QueueRequestRecord{State: RequestCancelled, Reason: "superseded", CancelDetail: "replaced by " + id}
	if r.ReplacementID() != id {
		t.Fatal("missing legacy successor")
	}
	r.CancelDetail = id
	if r.ReplacementID() != "" {
		t.Fatal("bare ID is not a legacy replacement message")
	}
	r.CancelDetail = "replaced by " + id
	r.SupersededBy = "invalid"
	if r.ReplacementID() != "" {
		t.Fatal("invalid structured ID fell back to display text")
	}
	r.SupersededBy = id
	r.Reason = "cancelled_by_owner"
	if r.ReplacementID() != "" {
		t.Fatal("owner cancellation must not link to another request")
	}
}

func TestLegacySwapCeilingRejectsImpossibleReadings(t *testing.T) {
	for _, reason := range []string{
		"swap used 1 bytes is not below 2",
		"swap used 1 bytes is not below 0",
		"swap used 01 bytes is not below 1",
		"swap used 9223372036854775808 bytes is not below 1",
		"swap used 2 bytes is not below 1 (unknown)",
	} {
		if legacySwapCeiling(reason) {
			t.Errorf("unexpected replacement for %q", reason)
		}
	}
}

func TestTargetReplacesResourceHoldsAcrossWorktrees(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	first := f.recorded(t, IntakeRequest{Head: a})
	for _, hold := range []string{"debounce", holdCPULoad, holdSwap, holdPressure} {
		if err := f.store.noteUnclaimed(first.ID, hold, drainNote{preclaimHold: hold}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.store.noteUnclaimed(first.ID, "heavy device pressure: memory pressure warning", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	second := f.recorded(t, IntakeRequest{Dir: f.worktree(t, "other", a), Head: b})
	f.wantReplaced(t, first.ID, second.ID)
}
