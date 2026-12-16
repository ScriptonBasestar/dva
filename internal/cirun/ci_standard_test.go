package cirun

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestStandardCIReceiptCompletenessAndLegacyCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name  string
		scope string
		steps []StepReport
		want  bool
	}{
		{"full passed", "full", []StepReport{{Name: "lint", Status: "succeeded"}}, true},
		{"partial passed", "partial", []StepReport{{Name: "lint", Status: "succeeded"}}, false},
		{"all skipped", "full", []StepReport{{Name: "docs", Status: "skipped"}}, false},
		{"failed", "full", []StepReport{{Name: "lint", Status: "failed"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Report{
				Status: "succeeded", Scope: tc.scope, Steps: tc.steps,
				Contract: config.StandardCIContract, ContractRevision: config.StandardCIContractRevision,
				Entrypoint: "commit", Satisfied: new(bool), Duration: time.Second,
			}
			if tc.name == "failed" {
				r.Status = "failed"
			}
			completeCIContractEvidence(&r)
			if r.Satisfied == nil || *r.Satisfied != tc.want {
				t.Fatalf("satisfied = %v, want %v", r.Satisfied, tc.want)
			}
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var got Report
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if got.Contract != config.StandardCIContract || got.ContractRevision != config.StandardCIContractRevision || got.Entrypoint != "commit" || got.Scope != tc.scope || got.Satisfied == nil || *got.Satisfied != tc.want {
				t.Fatalf("receipt lost CI completeness fields: %s", data)
			}
		})
	}

	legacy := []byte(`{"id":"old","root":"/repo","profile":"full","status":"succeeded","log_path":"","duration":"1s","steps":[],"attestation":{}}`)
	var old Report
	if err := json.Unmarshal(legacy, &old); err != nil {
		t.Fatalf("legacy receipt was rejected: %v", err)
	}
	if old.Satisfied != nil || old.Contract != "" {
		t.Fatalf("legacy receipt was upgraded into standard evidence: %#v", old)
	}
}

func TestJoinedStandardReceiptRequiresMatchingContractMetadata(t *testing.T) {
	opts := Options{Contract: config.StandardCIContract, Entrypoint: "full", Scope: "full"}
	passed := true
	want := Report{Contract: config.StandardCIContract, ContractRevision: config.StandardCIContractRevision, Entrypoint: "full", Scope: "full", Satisfied: &passed}
	if !matchesCIContractEvidence(want, opts) {
		t.Fatal("matching standard receipt was rejected")
	}
	for name, mutate := range map[string]func(*Report){
		"missing contract":  func(r *Report) { r.Contract = "" },
		"wrong revision":    func(r *Report) { r.ContractRevision = "old" },
		"wrong entrypoint":  func(r *Report) { r.Entrypoint = "commit" },
		"wrong scope":       func(r *Report) { r.Scope = "partial" },
		"missing satisfied": func(r *Report) { r.Satisfied = nil },
	} {
		t.Run(name, func(t *testing.T) {
			got := want
			mutate(&got)
			if matchesCIContractEvidence(got, opts) {
				t.Fatalf("mismatching standard receipt was accepted: %+v", got)
			}
		})
	}
}
