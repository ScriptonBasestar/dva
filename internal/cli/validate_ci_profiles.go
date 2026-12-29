package cli

import (
	"fmt"
	"reflect"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Matching steps are review candidates. Different triggers, budgets or inputs
// can justify the same list. Never include command bodies or environment data.
func detectCIProfileWarnings(c *config.Config) []string {
	var warnings []string
	type entry struct {
		name  string
		steps []config.CIStep
	}
	var seen []entry
	for _, name := range config.StandardCIEntrypointNames() {
		p, err := c.ResolveCIProfile(name)
		if err != nil {
			continue
		} // Validation reports invalid declarations separately.
		if p.Admission == nil {
			warnings = append(warnings, fmt.Sprintf("review missing explicit admission\nProfile: %s", name))
		}
		if len(p.Steps) == 0 {
			continue
		}
		for _, prev := range seen {
			if reflect.DeepEqual(prev.steps, p.Steps) {
				warnings = append(warnings, fmt.Sprintf("review identical ordered CI steps\nProfile: %s\nMatches: %s", name, prev.name))
				break
			}
		}
		seen = append(seen, entry{name, p.Steps})
	}
	return warnings
}
