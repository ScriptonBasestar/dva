package cli

import (
	"os"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

type ciPlanDispatch struct {
	cirun.DispatchPlan
	ExecutionLocation string `json:"execution_location"`
	PipechainLookup   bool   `json:"pipechain_lookup"`
}

// printCIPlan reports declarations only. The output does not authorize execution.
func printCIPlan(name string, profile config.CIProfile, selection ...*ciSelection) error {
	return printCIPlanForContract(name, profile, "", selection...)
}

func printCIPlanForContract(name string, profile config.CIProfile, contract string, selection ...*ciSelection) error {
	return printCIPlanWithInputs(name, profile, contract, nil, selection...)
}

func printCIPlanWithInputs(name string, profile config.CIProfile, contract string, inputs *cirun.QueueInputs, selection ...*ciSelection) error {
	var digest string
	hidden := false
	for _, step := range profile.Steps {
		if len(step.Environment) > 0 || (step.OCI != nil && len(step.OCI.Environment) > 0) {
			hidden = true
			break
		}
	}
	if !hidden {
		var err error
		digest, err = profileSHA256(profile)
		if err != nil {
			return err
		}
	}
	profile.Steps = append([]config.CIStep(nil), profile.Steps...)
	for i := range profile.Steps {
		step := &profile.Steps[i]
		step.Environment = redactCIPlanEnvironment(step.Environment)
		if step.OCI != nil {
			oci := *step.OCI
			oci.Environment = redactCIPlanEnvironment(oci.Environment)
			step.OCI = &oci
		}
	}
	kind, source := config.EffectiveCIKind(name, profile)
	var selected *ciSelection
	scope := "full"
	if len(selection) > 0 {
		selected = selection[0]
		if selected != nil {
			scope = "partial"
		}
	}
	dispatch := ciPlanDispatch{cirun.DirectPlan(name, profile), "invoking_host", !profile.QueueOnly && pipechainLookupEligible(selected, os.Getenv("DVA_CI_PIPECHAIN_REUSE_FILE"), ciFresh || profile.Fresh, ciQueue, ciProject, ciSubproject, os.Getenv("PIPECHAIN_BUILD_ID"))}
	if profile.QueueOnly {
		dispatch.ExecutionLocation = "queue"
		dispatch.Managed = false
	}
	return output.PrintJSON(struct {
		Schema           string               `json:"schema"`
		Name             string               `json:"name"`
		Contract         string               `json:"contract,omitempty"`
		ContractRevision string               `json:"contract_revision,omitempty"`
		Entrypoint       string               `json:"entrypoint,omitempty"`
		Scope            string               `json:"scope,omitempty"`
		ProfileSHA256    string               `json:"profile_sha256,omitempty"`
		BudgetKind       ciPlanBudgetKind     `json:"budget_kind"`
		Profile          config.CIProfile     `json:"profile"`
		Dispatch         ciPlanDispatch       `json:"dispatch"`
		Selection        *ciSelection         `json:"selection,omitempty"`
		NodeWorkerPlan   []cirun.NodeStepPlan `json:"node_worker_plan,omitempty"`
		QueueInputs      *cirun.QueueInputs   `json:"queue_inputs,omitempty"`
	}{
		Schema: "dva-ci-plan/1", Name: name, Contract: contract,
		ContractRevision: func() string {
			if contract == config.StandardCIContract {
				return config.StandardCIContractRevision
			}
			return ""
		}(),
		Entrypoint: name, Scope: scope, ProfileSHA256: digest,
		BudgetKind: ciPlanBudgetKind{kind, source}, Profile: profile,
		Dispatch: dispatch, Selection: selected, QueueInputs: inputs, NodeWorkerPlan: cirun.NodeWorkerPlan(profile),
	})
}

// ciPlanBudgetKind shows the budget kind the profile resolves with, so a
// reader can tell a declared kind from one implied by a standard name, and
// see when no kind applies (empty kind and source).
type ciPlanBudgetKind struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
}

func redactCIPlanEnvironment(env map[string]string) map[string]string {
	if env == nil {
		return nil
	}
	redacted := make(map[string]string, len(env))
	for key := range env {
		redacted[key] = "[redacted]"
	}
	return redacted
}
