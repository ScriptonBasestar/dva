package cimetrics

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSlowCompletedDiagnosticIsBoundedAndSeparate(t *testing.T) {
	p := NewParser(nil, nil)
	names := &testNames{ready: make(chan struct{}), allowed: map[string]map[string]bool{"pkg": {"TestKnown": true}}}
	close(names.ready)
	pkg := p.opaque("pkg")
	s := Snapshot{Incomplete: []Progress{{Package: pkg, Test: p.opaque("TestOpen")}}, IncompleteCount: 1, TimingsTruncated: true}
	for i := range 7 {
		seconds := float64(i)
		s.Completed = append(s.Completed, Progress{Package: pkg, Test: p.opaque("TestKnown/private"), Action: "pass", ElapsedSeconds: &seconds})
	}
	long := 99.0
	s.Completed = append(s.Completed,
		Progress{Package: pkg, Test: p.opaque("TestKnown"), Action: "pass", ElapsedSeconds: &long},
		Progress{Package: pkg, Action: "fail", ElapsedSeconds: &long},
		Progress{Package: "other", Test: "TestUnknown", Action: "pass", ElapsedSeconds: &long},
		Progress{Package: pkg, Test: "TestSkip", Action: "skip", ElapsedSeconds: &long},
		Progress{Package: pkg, Test: "TestMissing", Action: "pass"})
	before := slices.Clone(s.Completed)
	got := names.diagnosticSnapshot(p, s)
	var out strings.Builder
	reportUnfinished(&out, "sample", got)
	line := out.String()
	if !slices.Equal(before, s.Completed) || len(got.Completed) != 5 || elapsedRank(got.Completed[4]) != 3 ||
		strings.Count(line, "slow_completed=") != 5 || !strings.Contains(line, `slow_completed="pkg"/"TestKnown" elapsed_seconds=99.000 timings_truncated=true`) ||
		strings.Contains(line, "private") || strings.Contains(line, "TestUnknown") || strings.Contains(line, "TestSkip") {
		t.Fatal(line)
	}
}

func TestLateNamesOnlyAffectUnfinishedDiagnostic(t *testing.T) {
	names := &testNames{ready: make(chan struct{})}
	allowed, status := names.wait(t.Context())
	if status != "timeout" || allowed != nil {
		t.Fatalf("initial scan: %s", status)
	}
	p := NewParser(allowed, nil)
	for _, event := range []string{
		`{"Action":"run","Package":"pkg","Test":"TestKnown"}`,
		`{"Action":"run","Package":"pkg","Test":"TestKnown/private"}`,
		`{"Action":"run","Package":"pkg","Test":"TestOther"}`,
		`{"Action":"run","Package":"unverified","Test":"TestKnown"}`,
	} {
		_, _ = p.Write([]byte(event + "\n"))
	}
	p.Finish()
	s := p.Snapshot()
	before := slices.Clone(s.Incomplete)
	if len(before) != 4 || !slices.Equal(names.diagnosticSnapshot(p, s).Incomplete, before) {
		t.Fatal("pending scan changed diagnostic")
	}
	names.allowed = map[string]map[string]bool{
		"pkg":     {"TestKnown": true},
		"another": {"TestOther": true},
	}
	close(names.ready)
	got := names.diagnosticSnapshot(p, s)
	for i, event := range before {
		want := event
		if event.Package == p.opaque("pkg") {
			want.Package = "pkg"
			if event.Test == p.opaque("TestKnown") {
				want.Test = "TestKnown"
			}
		}
		if got.Incomplete[i] != want {
			t.Fatalf("event %d: got %+v, want %+v", i, got.Incomplete[i], want)
		}
	}
	if !slices.Equal(s.Incomplete, before) || s.Status != "partial" {
		t.Fatal("original evidence changed")
	}
}

func TestLateNamesFailClosed(t *testing.T) {
	p := NewParser(nil, nil)
	pkg := strings.Repeat("p", 161)
	test := strings.Repeat("T", 97)
	names := &testNames{ready: make(chan struct{}), allowed: map[string]map[string]bool{
		pkg: {"TestOK": true}, "pkg": {test: true},
	}}
	close(names.ready)
	s := Snapshot{Incomplete: []Progress{
		{Package: p.opaque(pkg), Test: p.opaque("TestOK")},
		{Package: p.opaque("pkg"), Test: p.opaque(test)},
	}}
	got := names.diagnosticSnapshot(p, s)
	if got.Incomplete[0] != s.Incomplete[0] || got.Incomplete[1].Test != s.Incomplete[1].Test {
		t.Fatal("length limits bypassed")
	}
	names.err = errors.New("scan failed")
	if !slices.Equal(names.diagnosticSnapshot(p, s).Incomplete, s.Incomplete) {
		t.Fatal("failed scan used")
	}
	names.err = nil
	p.noRandom = true
	if !slices.Equal(names.diagnosticSnapshot(p, s).Incomplete, s.Incomplete) {
		t.Fatal("matched without random identities")
	}
}
