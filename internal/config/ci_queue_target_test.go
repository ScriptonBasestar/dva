package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMergesCIQueueTarget(t *testing.T) {
	const profile = "  profiles:\n    full:\n      timeout: 1m\n      steps: [{name: unit, run: \"true\"}]\n"
	for _, tc := range []struct {
		name, module, override, want string
	}{
		{name: "root", want: "develop"},
		{name: "module", module: "ci:\n  queue_target: trunk\n", want: "trunk"},
		{name: "override", module: "ci:\n  queue_target: trunk\n", override: "ci:\n  queue_target: release/2\n", want: "release/2"},
		{name: "empty", override: "ci:\n  profiles:\n    full:\n      tool_jobs: 4\n", want: "develop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{FileName: "ci:\n  queue_target: develop\n" + profile}
			if tc.module != "" {
				files[FileName] = "modules: [x]\n" + files[FileName]
				files[filepath.Join(DotDirName, "x.yml")] = tc.module
			}
			if tc.override != "" {
				files[strings.TrimSuffix(FileName, ".yml")+OverrideExt] = tc.override
			}
			for name, data := range files {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.CI.QueueTarget != tc.want {
				t.Fatalf("queue_target = %q, want %q", cfg.CI.QueueTarget, tc.want)
			}
		})
	}
}

func TestCIQueueTargetValidation(t *testing.T) {
	profiles := map[string]CIProfile{"full": {Timeout: "1m", Steps: []CIStep{{Name: "unit", Run: "true"}}}}
	for _, name := range []string{"", "develop", "release/2.1", "a_b-c", "feature/x.y"} {
		cfg := Config{CI: &CIConfig{QueueTarget: name, Profiles: profiles}}
		if err := cfg.validateCIProfiles(); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"-develop", "refs/heads/develop", "a..b", "/a", "a/", "a//b", "a b", "a/-b", ".a", "a/.b", "a.", "a.lock", "a.lock/b",
		"a*", "a~1", "a^", "a:b", "a@{1}", "a\nb", strings.Repeat("a", 181)} {
		cfg := Config{CI: &CIConfig{QueueTarget: name, Profiles: profiles}}
		if err := cfg.validateCIProfiles(); err == nil || !strings.Contains(err.Error(), "ci.queue_target") {
			t.Errorf("%q: error = %v", name, err)
		}
	}
}
