package config

import (
	"strings"
	"testing"
)

func TestBaseIndependentConflicts(t *testing.T) {
	yes := true
	prepare := "echo $DVA_BASE"
	for _, change := range []func(*CIProfile){
		func(p *CIProfile) { p.QueueBaseRequired = true },
		func(p *CIProfile) { p.QueuePrepare = &prepare },
		func(p *CIProfile) { p.Steps[0].Condition = &CICondition{Run: prepare} },
		func(p *CIProfile) { p.Steps[0].Run = prepare },
		func(p *CIProfile) { p.Steps[0].Environment = map[string]string{"DVA_BASE": ""} },
	} {
		p := CIProfile{QueueBaseIndependent: &yes, Timeout: "1m", MaxParallel: 1, Steps: []CIStep{{Name: "test", Run: "true"}}}
		p.Admission = &CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "10s"}
		change(&p)
		if err := validateCIProfile("full", p); err == nil || !strings.Contains(err.Error(), "queue_base_independent") {
			t.Fatalf("conflicting declaration: %v", err)
		}
	}
}
