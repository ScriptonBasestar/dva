package cli

import (
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

// printCIPlan reports declarations only. The output does not authorize execution.
func printCIPlan(name string, profile config.CIProfile) error {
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
	return output.PrintJSON(struct {
		Schema  string           `json:"schema"`
		Name    string           `json:"name"`
		Profile config.CIProfile `json:"profile"`
	}{"dva-ci-plan/1", name, profile})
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
