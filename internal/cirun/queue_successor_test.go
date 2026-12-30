//go:build darwin || linux

package cirun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestSuccessorFeedback(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_allow_series: true\n", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
	in := IntakeRequest{Head: headOf(t, f.root), QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "develop.full"}}
	first := f.submit(t, in)
	if first.Record == nil {
		t.Fatalf("first: %+v", first)
	}
	var last QueueRequestRecord
	for _, label := range []string{"two", "three"} {
		writeTreeFile(t, filepath.Join(f.root, "src/input"), label)
		commitIntakeFixture(t, f.root, label)
		next := in
		next.Head = headOf(t, f.root)
		got := f.submit(t, next)
		if got.Record == nil {
			t.Fatalf("next: %+v", got)
		}
		last = *got.Record
	}
	id := first.Record.ID
	check := func(state string) {
		t.Helper()
		got := f.store.ResolveSuccessor(t.Context(), id)
		if got == nil || got.EffectiveResult != state || got.Satisfied != (state == RequestPass) || (state != "unresolved" && (got.ResolvedRequestID != last.ID || len(got.Chain) != 3)) {
			t.Fatalf("want %s: %+v", state, got)
		}
	}
	check(RequestPending)
	if n, err := f.store.purgeFinished(time.Hour, time.Now().Add(48*time.Hour), false); err != nil || n != 0 {
		t.Fatalf("purge %d %v", n, err)
	}
	write := func(r QueueRequestRecord) {
		t.Helper()
		if err := f.store.writeRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	last.State = RequestRunning
	write(last)
	check(RequestRunning)
	last.State = RequestPass
	last.Attempts = 1
	dir := filepath.Join(filepath.Dir(f.store.Dir), "ci")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	attempt := strings.Repeat("d", 32)
	last.Receipt = filepath.Join(dir, attempt+".json")
	write(last)
	check("unresolved")
	ok := true
	report := Report{ID: attempt, Status: "succeeded", Profile: last.Profile, Contract: "standard", ContractRevision: config.StandardCIContractRevision, Scope: "full", Entrypoint: last.Profile, Satisfied: &ok, Steps: []StepReport{{Status: "succeeded"}}, Request: &RequestObservation{ID: last.ID, Root: last.Root, Head: last.Head, Base: last.Base, Attempt: 1}}
	receipt := func() {
		t.Helper()
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(last.Receipt, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	receipt()
	check(RequestPass)
	if got := f.submit(t, in); got.Resolution == nil || !got.Resolution.Satisfied || got.Record.ID != id || got.ExitCode != 0 {
		t.Fatalf("replay: %+v", got)
	}
	// Simulate the last request moving to the target after the other
	// two were superseded on the task branch.
	rows, err := f.store.List(true)
	if err != nil || len(rows) != 3 {
		t.Fatalf("chain: %d %v", len(rows), err)
	}
	for i, r := range rows {
		r.QueueSeries = ""
		r.QueuePolicy = "latest-pending"
		r.SupersedeBranch = "refs/heads/task"
		r.PendingTarget = developTracking
		if i == 2 {
			r.SupersedeBranch, r.PendingTarget = developTracking, ""
		}
		write(r)
	}
	replay := rows[0]
	replay.QueueSeries = ""
	replay.QueuePolicy = "latest-pending"
	replay.SupersedeBranch = developTracking
	replay.Top = filepath.Join(f.root, "other")
	if got := f.store.completedSuccessor(t.Context(), replay); got == nil || !got.Resolution.Satisfied || got.Record.ID != id {
		t.Fatalf("target replay: %+v", got)
	}
	replay.SupersedeBranch = "refs/remotes/origin/other"
	if got := f.store.completedSuccessor(t.Context(), replay); got != nil {
		t.Fatal("unrelated target accepted")
	}
	for _, r := range rows {
		write(r)
	}
	if _, err := f.store.Result(id); err == nil {
		t.Fatal("direct proof for cancelled SHA")
	}
	report.Scope = "partial"
	receipt()
	check("unresolved")
	last.State = RequestFail
	report.Status = "failed"
	report.Steps = []StepReport{{Status: "failed"}}
	receipt()
	write(last)
	check(RequestFail)
	last.Executor = "different"
	write(last)
	check("unresolved")
	last.State, last.Reason, last.SupersededBy = RequestCancelled, "superseded", id
	last.Executor = ""
	write(last)
	check("unresolved")
}
