package cimetrics

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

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
