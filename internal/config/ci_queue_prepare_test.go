package config

import (
	"strings"
	"testing"
)

func TestQueuePrepareValidation(t *testing.T) {
	cmd := "make prepare"
	p := mergeCIProfile(CIProfile{
		Admission:   &CIAdmission{Class: "heavy", Priority: "background", WaitTimeout: "1m"},
		MaxParallel: 1, Timeout: "1m", Steps: []CIStep{{Name: "verify", Run: "true"}},
	}, CIProfile{QueuePrepare: &cmd})
	if p.QueuePrepare == nil || *p.QueuePrepare != cmd {
		t.Fatal("lost queue_prepare in merge")
	}
	if err := validateCIProfile("full", p); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*CIProfile){
		func(q *CIProfile) { q.Admission = nil },
		func(q *CIProfile) { blank := " "; q.QueuePrepare = &blank },
		func(q *CIProfile) { q.Steps = []CIStep{{Name: "queue-prepare", Run: "true"}} },
	} {
		q := p
		edit(&q)
		if err := validateCIProfile("full", q); err == nil || !strings.Contains(err.Error(), "queue_prepare") {
			t.Fatalf("unexpected validation: %v", err)
		}
	}
}
