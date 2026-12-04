package cimetrics

import (
	"context"
	"strings"
	"testing"
)

func TestRetryFailureSelectsOnlyUnambiguousLeaf(t *testing.T) {
	failures := []retryFailure{{Package: "p", Test: "TestParent/child"}, {Package: "p", Test: "TestParent"}}
	got, err := singleRetryFailure(failures)
	if err != nil || got.Test != "TestParent/child" {
		t.Fatalf("leaf=%+v error=%v", got, err)
	}
	failures = append(failures, retryFailure{Package: "p", Test: "TestOther"})
	if _, err := singleRetryFailure(failures); err == nil {
		t.Fatal("multiple failed tests must be ambiguous")
	}
}

func TestRetryObservationRequiresRecognizedTests(t *testing.T) {
	p := NewParser(map[string]map[string]bool{"p": {"TestKnown": true}}, nil)
	for _, line := range []string{
		`{"Action":"start","Package":"p"}`,
		`{"Action":"run","Package":"p","Test":"TestKnown"}`,
		`{"Action":"fail","Package":"p","Test":"TestKnown"}`,
		`{"Action":"fail","Package":"p"}`,
	} {
		_, _ = p.Write([]byte(line + "\n"))
	}
	p.Finish()
	if p.Snapshot().Status != "complete" || len(p.retryFailures) != 1 || p.retryFailures[0].Test != "TestKnown" {
		t.Fatalf("valid failure not retained: %+v", p.retryFailures)
	}
}

func TestRetryEvidenceRejectsUnsupportedInvocation(t *testing.T) {
	for _, argv := range [][]string{
		{"go", "test", "-json", "-run=TestA", "./..."},
		{"go", "test", "-json", "-exec", "custom", "./..."},
		{"go", "test", "-json", "-count=1", "./..."},
	} {
		if got := prepareRetryEvidence(context.Background(), "/unused", "dev-test", argv); got != nil {
			t.Fatalf("accepted unsupported command %s", strings.Join(argv, " "))
		}
	}
}
