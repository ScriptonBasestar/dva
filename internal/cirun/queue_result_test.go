//go:build darwin || linux

package cirun

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueResult(t *testing.T) {
	s := newTestStore(t)
	dir := filepath.Join(filepath.Dir(s.Dir), "ci")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	initial := testRecord("key")
	initial.Base = strings.Repeat("b", 40)
	sub, err := s.submit(initial, false)
	if err != nil {
		t.Fatal(err)
	}
	r := sub.Record
	id := strings.Repeat("c", 32)
	r.State, r.Attempts, r.Receipt = RequestPass, 2, filepath.Join(dir, id+".json")
	report := Report{ID: id, Status: "succeeded", Profile: r.Profile, Root: "/temporary-drain", Request: &RequestObservation{ID: r.ID, Root: r.Root, Head: r.Head, Base: r.Base, Attempt: 2}}
	write := func(rec QueueRequestRecord, rep Report) {
		t.Helper()
		lock, err := s.lock(true)
		if err != nil {
			t.Fatal(err)
		}
		defer releaseStoreLock(lock)
		if err = s.writeRecord(rec); err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(r.Receipt, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(r, report)
	_, binding, err := s.GetBound(r.ID)
	if err != nil || len(binding) != 64 {
		t.Fatalf("binding: %q %v", binding, err)
	}
	got, err := s.Result(r.ID)
	if err != nil || got != (QueueResult{1, r.ID, binding, "succeeded", 2, id}) {
		t.Fatalf("pass: %+v %v", got, err)
	}
	failed := report
	failed.Status = "failed"
	failed.Steps = []StepReport{{Status: "failed"}}
	fail := r
	fail.State = RequestFail
	write(fail, failed)
	got, err = s.Result(r.ID)
	if err != nil || got.Outcome != "failed" || got.Binding == binding {
		t.Fatalf("fail: %+v %v", got, err)
	}

	for name, alter := range map[string]func(*QueueRequestRecord, *Report){
		"joined":           func(q *QueueRequestRecord, _ *Report) { q.Reason = ReasonJoined },
		"foreign":          func(q *QueueRequestRecord, _ *Report) { q.UID++ },
		"retry":            func(q *QueueRequestRecord, _ *Report) { q.State = RequestPending },
		"claimed":          func(q *QueueRequestRecord, _ *Report) { q.State = RequestRunning },
		"unknown":          func(q *QueueRequestRecord, _ *Report) { q.State = RequestUnknown },
		"skipped":          func(q *QueueRequestRecord, _ *Report) { q.State = RequestSkipped },
		"outside":          func(q *QueueRequestRecord, _ *Report) { q.Receipt = filepath.Join(filepath.Dir(dir), id+".json") },
		"missing":          func(q *QueueRequestRecord, _ *Report) { q.Receipt = "" },
		"unbound":          func(_ *QueueRequestRecord, p *Report) { p.Request = nil },
		"old":              func(_ *QueueRequestRecord, p *Report) { p.Request.Attempt-- },
		"wrong id":         func(_ *QueueRequestRecord, p *Report) { p.Request.ID = "other" },
		"wrong root":       func(_ *QueueRequestRecord, p *Report) { p.Request.Root = "/other" },
		"wrong head":       func(_ *QueueRequestRecord, p *Report) { p.Request.Head = "other" },
		"wrong base":       func(_ *QueueRequestRecord, p *Report) { p.Request.Base = "" },
		"wrong profile":    func(_ *QueueRequestRecord, p *Report) { p.Profile = "dev" },
		"wrong subproject": func(_ *QueueRequestRecord, p *Report) { p.Subproject = "other" },
		"wrong receipt":    func(_ *QueueRequestRecord, p *Report) { p.ID = strings.Repeat("e", 32) },
		"stale":            func(_ *QueueRequestRecord, p *Report) { p.Status = "stale" },
		"launch only": func(q *QueueRequestRecord, p *Report) {
			q.State = RequestFail
			p.Status = "failed"
			p.Steps = []StepReport{{Status: "failed", LaunchFailed: true}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			rec, rep, request := r, report, *report.Request
			rep.Request = &request
			alter(&rec, &rep)
			write(rec, rep)
			if result, e := s.Result(r.ID); !errors.Is(e, ErrResultUnavailable) || result != (QueueResult{}) {
				t.Fatalf("%+v %v", result, e)
			}
		})
	}
	write(r, report)
	target := filepath.Join(dir, "other")
	if err = os.Rename(r.Receipt, target); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(target, r.Receipt); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Result(r.ID); !errors.Is(err, ErrResultUnavailable) {
		t.Fatalf("symlink: %v", err)
	}
}
