package config

import (
	"strings"
	"testing"
)

func TestQueueOnlyRequiresQueueCompatibleProfile(t *testing.T) {
	base := CIProfile{
		Admission:   &CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "1m"},
		MaxParallel: 1, Timeout: "1m", Steps: []CIStep{{Name: "verify", Run: "true"}},
	}
	p := mergeCIProfile(base, CIProfile{QueueOnly: true})
	p = mergeCIProfile(p, CIProfile{Description: "override"})
	if !p.QueueOnly {
		t.Fatal("queue_only lost while merging")
	}
	if err := validateCIProfile("verify", p); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*CIProfile){
		func(q *CIProfile) { q.Admission = nil },
		func(q *CIProfile) { q.ExternalGitInputs = []CIExternalGitInput{{Path: "../other", Base: "main"}} },
	} {
		q := p
		edit(&q)
		if err := validateCIProfile("verify", q); err == nil || !strings.Contains(err.Error(), "queue_only") {
			t.Fatalf("unexpected validation: %v", err)
		}
	}
}
