package cirun

import "github.com/ScriptonBasestar/dva/internal/config"

func applyCIContractEvidence(report *Report, opts Options) {
	// A direct wait can end before execution measures its inputs.
	if w := opts.directWait; w != nil {
		report.RequestedHead = w.head
	}
	if opts.Contract != config.StandardCIContract {
		return
	}
	passed := false
	report.Contract = opts.Contract
	report.ContractRevision = config.StandardCIContractRevision
	report.Entrypoint = opts.Entrypoint
	report.Scope = opts.Scope
	report.Satisfied = &passed
}

func completeCIContractEvidence(report *Report) {
	if report.Contract != config.StandardCIContract || report.Satisfied == nil {
		return
	}
	passed := report.Scope == "full" && report.Status == "succeeded"
	if passed {
		passed = false
		for _, step := range report.Steps {
			if step.Status == "succeeded" {
				passed = true
				break
			}
		}
	}
	report.Satisfied = &passed
}

func matchesCIContractEvidence(report Report, opts Options) bool {
	if opts.Contract == "" {
		return true
	}
	return report.Contract == opts.Contract &&
		report.ContractRevision == config.StandardCIContractRevision &&
		report.Entrypoint == opts.Entrypoint &&
		report.Scope == opts.Scope &&
		report.Satisfied != nil
}
