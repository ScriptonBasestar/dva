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
	t.Parallel()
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
	t.Run("standard evidence", func(t *testing.T) {
		if v, err := s.ResultStandard(r.ID); err != nil || v.Version != 3 || v.Standard != nil {
			t.Fatalf("legacy: %+v %v", v, err)
		}
		passed := true
		standard := report
		standard.Contract, standard.ContractRevision = "standard", strings.Repeat("e", 40)
		standard.Entrypoint, standard.Scope, standard.Satisfied = r.Profile, "full", &passed
		standard.Steps = []StepReport{{Status: "succeeded"}}
		write(r, standard)
		v, err := s.ResultStandard(r.ID)
		if err != nil || v.Version != 3 || v.AttemptID != id || v.Binding != binding ||
			v.Standard == nil || v.Standard.ContractRevision != standard.ContractRevision || !v.Standard.Satisfied {
			t.Fatalf("standard: %+v %v", v, err)
		}
		for name, alter := range map[string]func(*Report){
			"missing satisfied": func(p *Report) { p.Satisfied = nil },
			"wrong contract":    func(p *Report) { p.Contract = "legacy" },
			"private revision":  func(p *Report) { p.ContractRevision = "/private/path" },
			"wrong entrypoint":  func(p *Report) { p.Entrypoint = "dev" },
			"unknown scope":     func(p *Report) { p.Scope = "unknown" },
			"partial satisfied": func(p *Report) { p.Scope = "partial" },
			"empty success":     func(p *Report) { p.Steps = nil },
		} {
			t.Run(name, func(t *testing.T) {
				changed := standard
				alter(&changed)
				write(r, changed)
				v, err := s.ResultStandard(r.ID)
				if err != nil || v.Standard != nil {
					t.Fatalf("invalid evidence exposed: %+v %v", v, err)
				}
			})
		}
		partial := standard
		notSatisfied := false
		partial.Scope, partial.Satisfied = "partial", &notSatisfied
		write(r, partial)
		v, err = s.ResultStandard(r.ID)
		if err != nil || v.Standard == nil || v.Standard.Scope != "partial" || v.Standard.Satisfied {
			t.Fatalf("partial: %+v %v", v, err)
		}
		write(r, report)
	})
	t.Run("junit", func(t *testing.T) {
		if detail, err := s.ResultDiagnostics(r.ID); err != nil || detail.JUnit != nil {
			t.Fatal("legacy record")
		}
		root := t.TempDir()
		names := []string{"private-one.xml", "private-two.xml"}
		capture := prepareJUnit(root, names)
		save := func(second string) QueueRequestRecord {
			t.Helper()
			writeIntakeFile(t, filepath.Join(root, names[0]), `<testsuite tests="1"><testcase name="private-name"/></testsuite>`)
			writeIntakeFile(t, filepath.Join(root, names[1]), second)
			rec := r
			rec.JUnit = capture.collect(s, r.ID, report, r.Attempts)
			if rec.JUnit.Status != "stored" {
				t.Fatalf("capture: %s", rec.JUnit.Status)
			}
			write(rec, report)
			return rec
		}
		check := func(state string, want *JUnitCounts) {
			t.Helper()
			got, err := s.ResultDiagnostics(r.ID)
			if err != nil || got.Outcome != "succeeded" || got.JUnit == nil || got.JUnit.Status != state {
				t.Fatalf("result: %+v %v", got, err)
			}
			j := got.JUnit
			if want != nil {
				if j.Totals == nil || *j.Totals != *want || len(j.Reports) != 2 || j.Reports[0].Tests != 1 {
					t.Fatalf("counts: %+v", j)
				}
			} else if j.Totals != nil || j.Reports != nil {
				t.Fatal("untrusted counts exposed")
			}
			b, err := json.Marshal(got)
			if err != nil || strings.Contains(string(b), "private-") || strings.Contains(string(b), root) {
				t.Fatal("private diagnostic")
			}
			basic, err := s.Result(r.ID)
			if err != nil || basic.Version != 1 || basic.Binding != got.Binding {
				t.Fatal("basic result changed")
			}
		}
		save(`<testsuite><testcase name="x"/></testsuite>`)
		check("clean", &JUnitCounts{Tests: 2})
		save(`<testsuite/>`)
		check("incomplete", &JUnitCounts{Tests: 1})
		save(`<testsuite><testcase name="x"><skipped/></testcase></testsuite>`)
		check("incomplete", &JUnitCounts{Tests: 2, Skipped: 1})
		save(`<testsuite tests="1"/>`)
		check("invalid", nil)
		rec := save(`<testsuite><testcase name="x"><failure/></testcase></testsuite>`)
		check("failed", &JUnitCounts{Tests: 2, Failures: 1})
		for _, tc := range []struct {
			state string
			edit  func(*QueueJUnitEvidence)
		}{
			{"partial", func(e *QueueJUnitEvidence) { e.Status = "partial" }},
			{"invalid", func(e *QueueJUnitEvidence) { e.Attempt++ }},
			{"invalid", func(e *QueueJUnitEvidence) { e.RunID = "wrong" }},
			{"invalid", func(e *QueueJUnitEvidence) { e.Archive += ".elsewhere" }},
			{"invalid", func(e *QueueJUnitEvidence) { e.Files++ }},
			{"invalid", func(e *QueueJUnitEvidence) { e.SHA256 = "changed" }},
		} {
			altered := rec
			e := *rec.JUnit
			tc.edit(&e)
			altered.JUnit = &e
			write(altered, report)
			check(tc.state, nil)
		}
		write(rec, report)
		if err := os.WriteFile(rec.JUnit.Archive, []byte("corrupt"), 0600); err != nil {
			t.Fatal(err)
		}
		check("invalid", nil)
		if err := os.Remove(rec.JUnit.Archive); err != nil {
			t.Fatal(err)
		}
		check("unavailable", nil)
	})
	write(r, report)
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
