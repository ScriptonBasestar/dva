package lifecycle

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestStopTimeout(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  *config.ProcessPluginConfig
		want time.Duration
	}{
		"no process config": {nil, haltExitTimeout},
		"undeclared":        {&config.ProcessPluginConfig{}, haltExitTimeout},
		"declared":          {&config.ProcessPluginConfig{StopTimeout: 40}, 40 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			if got := stopTimeout(tc.cfg); got != tc.want {
				t.Errorf("stopTimeout = %s, want %s", got, tc.want)
			}
		})
	}
}

// The plan path converts the native runner itself instead of going through SortedStack.
func TestPlanEntryCarriesNativeStopTimeout(t *testing.T) {
	entry, err := materializeResolvedEntry(ResolvedEntry{
		Name:         "api",
		StackEntry:   &config.LifecycleEntry{},
		RunnerConfig: &config.NativeRunnerConfig{Run: "java -jar api.jar", StopTimeout: 40},
	})
	if err != nil {
		t.Fatalf("materializeResolvedEntry: %v", err)
	}
	if entry.Process == nil || entry.Process.StopTimeout != 40 {
		t.Fatalf("Process = %+v, want StopTimeout 40", entry.Process)
	}
}
