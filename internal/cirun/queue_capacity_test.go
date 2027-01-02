//go:build darwin || linux

package cirun

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSessionFeedbackLimit(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	source := QueueSubmission{Kind: "ai_agent", SessionID: "session"}
	request := func(i int) QueueRequestRecord {
		r := testRecord(fmt.Sprint(i))
		r.CommonDir = fmt.Sprintf("/repo-%d/.git", i)
		r.Head = fmt.Sprintf("%040x", i+1)
		r.QueuePurpose = "optional"
		r.Estimate.Class = "heavy"
		return r
	}
	submit := func(r QueueRequestRecord, rerun bool, origin QueueSubmission) submitResult {
		t.Helper()
		origin.QueueIntent = r.QueueIntent
		got, err := store.submitObserved(r, rerun, origin)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for i := range 9 {
		source.TaskID = fmt.Sprintf("task-%d", i)
		got := submit(request(i), false, source)
		if got.Outcome != submitRecorded {
			t.Fatalf("admission %d: %+v", i, got)
		}
		state := RequestFail
		if i == 1 {
			state = RequestPass
		}
		finishRequest(t, store, got.Record.ID, state)
	}
	// The last slot must be reserved atomically across distinct keys.
	var wg sync.WaitGroup
	for i := 9; i < 11; i++ {
		wg.Go(func() {
			r := request(i)
			origin := source
			origin.QueueIntent = r.QueueIntent
			got, err := store.submitObserved(r, false, origin)
			if err != nil || (got.Outcome != submitRecorded && (got.NotCreated == nil || got.NotCreated.Reason != "session_optional_full_limit")) {
				t.Errorf("concurrent admission %d: %+v %v", i, got, err)
			}
		})
	}
	wg.Wait()
	rows, err := store.List(true)
	if err != nil || len(rows) != 10 {
		t.Fatalf("retained requests: %d %v", len(rows), err)
	}
	live := rows[9]
	if got := submit(live, false, source); got.Outcome != submitLive || got.Record.ID != live.ID {
		t.Fatalf("join: %+v", got)
	}
	if got := submit(request(1), false, source); got.Outcome != submitFinished || got.Record.State != RequestPass {
		t.Fatalf("finished result: %+v", got)
	}
	fresh := request(11)
	fresh.Fresh = true
	fresh.CommonDir = "/other/.git"
	for _, got := range []submitResult{submit(fresh, false, source), submit(request(0), true, source)} {
		if got.NotCreated == nil || got.NotCreated.Reason != "session_optional_full_limit" || got.NotCreated.ExitCode != 2 || got.Record.ID != "" {
			t.Fatalf("expected refusal without ID: %+v", got)
		}
	}
	for i, purpose := range []string{"required", "user"} {
		r := request(12 + i)
		r.QueuePurpose = purpose
		origin := source
		origin.QueueIntent = r.QueueIntent
		if err := origin.checkPurposeReference(purpose + ":session-limit-test"); err != nil {
			t.Fatal(err)
		}
		if got := submit(r, false, origin); got.Outcome != submitRecorded {
			t.Fatalf("%s obligation: %+v", purpose, got)
		}
	}
	source.SessionID = "other"
	if got := submit(request(14), false, source); got.Outcome != submitRecorded {
		t.Fatalf("other session: %+v", got)
	}
}

func TestSessionFeedbackWindow(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	source := QueueSubmission{Kind: "ai_agent", SessionID: "session", Outcome: "recorded", At: now}
	r := testRecord("full")
	r.QueuePurpose = "optional"
	r.State = RequestCancelled
	r.Submissions = []QueueSubmission{source}
	rows := make([]QueueRequestRecord, 10)
	for i := range rows {
		rows[i] = r
		rows[i].CommonDir = fmt.Sprintf("/session-%d/.git", i)
	}
	if sessionFeedbackLimit(rows, r, source, now) == nil {
		t.Fatal("cancelled admissions must count")
	}
	rows[0].Submissions = []QueueSubmission{source}
	rows[0].Submissions[0].At = now.Add(-24 * time.Hour)
	rows[0].observeSubmission(QueueSubmission{Kind: "ai_agent", SessionID: "session", Outcome: "joined", At: now})
	if sessionFeedbackLimit(rows, r, source, now) != nil {
		t.Fatal("expired admission and later join must not count")
	}
	rows[0].Submissions[0].At = now
	source.SessionID = ""
	if sessionFeedbackLimit(rows, r, source, now) != nil {
		t.Fatal("missing session must not share a quota")
	}
}

func TestHeavyRepositoryCapacity(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	request := func(i int) QueueRequestRecord {
		r := testRecord(fmt.Sprint(i))
		r.Top = fmt.Sprintf("/tree/%d", i)
		r.Estimate.Class = "heavy"
		r.QueuePurpose = "optional"
		return r
	}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			res, err := store.submit(request(i), false)
			if err != nil {
				t.Error(err)
				return
			}
			if res.NotCreated != nil && (res.NotCreated.Capacity == nil || res.NotCreated.Capacity.AutomaticRetry || len(res.NotCreated.Capacity.Conflicts) != 1 || res.NotCreated.Capacity.Limit != 1) {
				t.Errorf("unexpected refusal: %+v", res.NotCreated)
			}
		})
	}
	wg.Wait()
	rows, err := store.List(false)
	if err != nil || len(rows) != 1 {
		t.Fatalf("waiting %d %v", len(rows), err)
	}
	if res, err := store.submit(rows[0], false); err != nil || res.Outcome != submitLive {
		t.Fatalf("join %+v %v", res, err)
	}
	required := request(11)
	required.QueuePurpose = "required"
	if res, err := store.submit(required, false); err != nil || res.Outcome != submitRecorded {
		t.Fatalf("required %+v %v", res, err)
	}
	backlog := rows[:1:1]
	for i := range 154 {
		other := request(i + 20)
		other.State = RequestPending
		other.CommonDir = "/other/.git"
		backlog = append(backlog, other)
	}
	refusal, _ := capacityDecision(backlog, request(12), QueueSubmission{}, nil)
	if refusal == nil || refusal.Capacity.Limit != 1 || refusal.Capacity.HostPending != 155 {
		t.Fatalf("pressure %+v", refusal)
	}
}

func TestRequiredCapacityPressureBoundary(t *testing.T) {
	t.Parallel()
	request := func(key, head, common string) QueueRequestRecord {
		r := testRecord(key)
		r.Head, r.CommonDir = strings.Repeat(head, 40), common
		r.Estimate.Class = "heavy"
		r.QueuePurpose, r.QueuePolicy = "required", "latest-pending"
		r.RequiredProfile = strings.Repeat("f", 64)
		return r
	}
	for _, tc := range []struct {
		pending int // heavy requests waiting on the host before the second one
		refused bool
	}{{heavyBacklogThreshold - 1, false}, {heavyBacklogThreshold, true}} {
		t.Run(fmt.Sprint(tc.pending), func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t)
			submit := func(r QueueRequestRecord) submitResult {
				t.Helper()
				got, err := store.submit(r, false)
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			waiting := submit(request("first", "a", "/r/.git"))
			if waiting.Outcome != submitRecorded {
				t.Fatalf("first: %+v", waiting)
			}
			for i := range tc.pending - 1 {
				key := fmt.Sprintf("other-%d", i)
				if got := submit(request(key, "c", "/"+key+"/.git")); got.Outcome != submitRecorded {
					t.Fatalf("%s: %+v", key, got)
				}
			}
			got := submit(request("second", "b", "/r/.git"))
			if !tc.refused {
				if got.Outcome != submitRecorded {
					t.Fatalf("below pressure: %+v", got)
				}
				return
			}
			if got.NotCreated == nil || got.NotCreated.Capacity == nil || got.NotCreated.Reason != "repository_pending_limit" || got.Record.ID != "" {
				t.Fatalf("under pressure: %+v", got)
			}
			c := got.NotCreated.Capacity
			if c.Limit != 1 || c.HostPending != tc.pending || len(c.Conflicts) != 1 || c.Conflicts[0].ID != waiting.Record.ID {
				t.Fatalf("pressure capacity: %+v", c)
			}
			pinned := request("pinned", "b", "/r/.git")
			pinned.QueuePolicy = "all"
			user := request("user", "b", "/r/.git")
			user.QueuePurpose = "user"
			for _, r := range []QueueRequestRecord{pinned, user} {
				if got := submit(r); got.Outcome != submitRecorded {
					t.Errorf("%s request refused: %+v", r.Key, got.NotCreated)
				}
			}
			if rec, err := store.Get(waiting.Record.ID); err != nil || rec.State != RequestPending {
				t.Errorf("existing waiter = %+v %v, want pending", rec, err)
			}
		})
	}
}

func TestCapacityConflictTaskDetails(t *testing.T) {
	t.Parallel()
	row := testRecord("waiting")
	row.ID, row.State, row.QueuePurpose, row.Estimate.Class = "20261229T083353Z-00000001", RequestPending, "optional", "heavy"
	next := row
	next.ID, next.Head = "", strings.Repeat("b", 40)
	for _, tc := range []struct {
		task, session, wantTask string
		wantOther               bool
	}{
		{"TASK-662", "theirs", "TASK-662", true},
		{"TASK-662", "mine", "TASK-662", false},
		{"see /home/me/secret notes", "theirs", "", true},
	} {
		row.Submissions = []QueueSubmission{{TaskID: tc.task, SessionID: tc.session}}
		refusal, _ := capacityDecision([]QueueRequestRecord{row}, next, QueueSubmission{SessionID: "mine"}, nil)
		if refusal == nil || len(refusal.Capacity.Conflicts) != 1 {
			t.Fatalf("%q: %+v", tc.task, refusal)
		}
		want := PendingConflict{ID: row.ID, Profile: row.Profile, Head: row.Head, Task: tc.wantTask, OtherSession: tc.wantOther}
		if got := refusal.Capacity.Conflicts[0]; got != want {
			t.Errorf("conflict = %+v, want %+v", got, want)
		}
	}
}

func TestConsolidationPreviewAndIntake(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "first")
	first := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a})
	other := f.worktree(t, "topic", a)
	b := f.commit(t, other, "second")
	second := f.seedPending(t, IntakeRequest{Dir: other, Head: b})
	f.integrate(t, b)
	plan, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Before != 2 || plan.After != 1 || plan.Replacements[first.ID] != second.ID || plan.Incomplete {
		t.Fatalf("preview %+v %v", plan, err)
	}
	if f.record(t, first.ID).State != RequestPending {
		t.Fatal("preview mutated queue")
	}
	c := f.commit(t, other, "third")
	f.integrate(t, c)
	third := f.recorded(t, IntakeRequest{Dir: other, Head: c})
	f.wantReplaced(t, first.ID, third.ID)
	f.wantReplaced(t, second.ID, third.ID)
	plan, err = f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Before != 1 || plan.Saved != 0 {
		t.Fatalf("repeat %+v %v", plan, err)
	}
}

func TestPressureAllowsNonGrowingReplacement(t *testing.T) {
	t.Parallel()
	// A retained backlog can predate the limit. Two full ancestors, two
	// independent profiles, shared and attempted full, another independent
	// check, and six required requests share this checkout.
	rows := make([]QueueRequestRecord, 155)
	for i := range rows {
		r := testRecord(fmt.Sprint(i))
		r.ID = fmt.Sprintf("20261229T083353Z-%08x", i)
		r.RequestedAt = time.Unix(1000+int64(i), 0)
		r.State = RequestPending
		r.QueuePurpose = "optional"
		r.Estimate.Class = "heavy"
		r.LiveJoins = new(uint64)
		r.QueuePolicy = "latest-pending"
		r.SupersedeBranch = developTracking
		switch {
		case i >= 13:
			r.CommonDir = "/other/.git"
		case i >= 7:
			r.QueuePurpose = "required"
		case i == 6:
			r.Profile = "other"
		case i == 5:
			r.Attempts = 1
		case i == 4:
			*r.LiveJoins = 1
		case i >= 2:
			r.Profile = "provenance"
		}
		rows[i] = r
	}
	next := rows[0]
	next.ID = ""
	next.Head = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	for n := 0; n <= 2; n++ {
		proof := map[string]QueueRequestRecord{}
		for _, r := range rows[:n] {
			proof[r.ID] = r
		}
		refusal, retire := capacityDecision(rows, next, QueueSubmission{}, proof)
		if (refusal == nil) != (n > 0) || len(retire) != n {
			t.Fatalf("ancestors %d: refusal %+v retire %d", n, refusal, len(retire))
		}
		for i, r := range retire {
			if r.ID != rows[i].ID || r.ReplacementRetentionReason() != "requires_pair_verification" {
				t.Fatalf("retired protected request %s", r.ID)
			}
		}
	}
	// A join after the ancestry check invalidates the snapshot.
	prior := rows[0]
	rows[0].LiveJoins = new(uint64)
	*rows[0].LiveJoins = 1
	if refusal, retire := capacityDecision(rows, next, QueueSubmission{}, map[string]QueueRequestRecord{prior.ID: prior}); refusal == nil || len(retire) > 0 {
		t.Fatal("joined request reclaimed")
	}
}

func TestSessionRepoOptionalFull(t *testing.T) {
	now := time.Now()
	source := QueueSubmission{Kind: "ai_agent", SessionID: "agent", At: now, Outcome: "recorded"}
	r := testRecord("key")
	r.QueuePurpose = "optional"
	r.Submissions = []QueueSubmission{source}
	rows := []QueueRequestRecord{r, r, r}
	if got := sessionFeedbackLimit(rows, r, source, now); got == nil || got.Reason != "session_repository_optional_full_limit" {
		t.Fatal(got)
	}
	rows[0].CommonDir = "/other/.git"
	if got := sessionFeedbackLimit(rows, r, source, now); got != nil {
		t.Fatal(got)
	}
}

func TestHostCapacityUsesOnlyIntegratedPairs(t *testing.T) {
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "first")
	first := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a})
	other := f.worktree(t, "topic", a)
	b := f.commit(t, other, "next")
	second := f.seedPending(t, IntakeRequest{Dir: other, Head: b})
	if _, err := f.store.consolidateForSlot(t.Context(), first); err != nil || f.record(t, first.ID).State != RequestPending {
		t.Fatal(err)
	}
	f.integrate(t, b)
	if ok, err := f.store.consolidateForSlot(t.Context(), first); err != nil || !ok {
		t.Fatal(ok, err)
	}
	f.wantReplaced(t, first.ID, second.ID)
}

func TestExpandedAdmission(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(queuePolicyEnv, filepath.Join(dir, "priorities.json"))
	file := filepath.Join(dir, "dva-queue-capacity.json")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"version":1,"repositories":{"/r":"expanded"}}`)
	store := newTestStore(t)
	for i := range 3 {
		r := testRecord(fmt.Sprint(i))
		r.QueuePurpose, r.Estimate.Class = "optional", "heavy"
		r.Top = fmt.Sprintf("/linked/%d", i)
		got, err := store.submit(r, false)
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 && got.Outcome != submitRecorded {
			t.Fatal(got)
		}
		if i == 2 && (got.NotCreated == nil || got.NotCreated.Capacity.Limit != 2) {
			t.Fatal(got)
		}
	}
	if ok, err := expandedRepository("/r/other/.git"); ok || err != nil {
		t.Fatal(ok, err)
	}
	now := time.Now()
	source := QueueSubmission{Kind: "ai_agent", SessionID: "agent", At: now, Outcome: "recorded"}
	r := testRecord("other")
	r.QueuePurpose, r.expandedCapacity, r.Submissions = "optional", true, []QueueSubmission{source}
	rows := []QueueRequestRecord{r, r, r, r, r}
	if sessionFeedbackLimit(rows[:4], r, source, now) != nil || sessionFeedbackLimit(rows, r, source, now) == nil {
		t.Fatal("expanded session boundary")
	}
	write(`{"version":1,"repositories":{"/r":"expanded","/r":"expanded"}}`)
	if _, err := expandedRepository("/r/.git"); err == nil {
		t.Fatal("duplicate grant")
	}
}
