package ciretry

// These exact selectors were reviewed for local, bounded execution. Additions
// require reviewing the entire test, including fixtures and package setup.
var localSelectors = map[string]map[string]string{
	"github.com/ScriptonBasestar/dva/internal/integration": {
		"TestConfigEnvGatedCommandsRealBinary/show:_the_terminal_gate_fires_before_sops_runs,_with_no_controlling_terminal_to_satisfy_it": "integration",
	},
	"github.com/ScriptonBasestar/dva/tools/internal/cimetrics": {
		"TestRetryFailureSelectsOnlyUnambiguousLeaf": "dev-test",
	},
}

func localRetrySelector(check, pkg, name string) bool {
	expected, ok := localSelectors[pkg][name]
	return ok && (check == expected || (expected == "dev-test" && check == "unit"))
}
