package config

import (
	"fmt"
	"strings"
	"testing"
)

// The schema describes a process in three separate definitions.
func TestSchemaStopTimeout(t *testing.T) {
	for name, entry := range map[string]string{
		"runners.native":  "{default_runner: native, runners: {native: {run: ./api, stop_timeout: %d}}}",
		"runners.process": "{default_runner: process, runners: {process: {command: ./api, stop_timeout: %d}}}",
		"process":         "{plugin: process, process: {command: ./api, stop_timeout: %d}}",
	} {
		t.Run(name, func(t *testing.T) {
			load := func(seconds int) error {
				content := fmt.Sprintf("version: \"0.1.0\"\nstack:\n  api: "+entry+"\n", seconds)
				return loadConfigForSchemaTest(t, t.TempDir(), content).Validate()
			}
			if err := load(40); err != nil {
				t.Errorf("stop_timeout: 40 rejected: %v", err)
			}
			if err := load(0); err == nil || !strings.Contains(err.Error(), "stop_timeout") {
				t.Errorf("stop_timeout: 0: err = %v, want a stop_timeout violation", err)
			}
		})
	}
}

func TestMergeStopTimeout(t *testing.T) {
	native := &NativeRunnerConfig{StopTimeout: 20}
	mergeNativeRunnerConfig(native, &NativeRunnerConfig{Dir: "api"})
	if native.StopTimeout != 20 {
		t.Errorf("native: undeclared override changed StopTimeout to %d", native.StopTimeout)
	}
	mergeNativeRunnerConfig(native, &NativeRunnerConfig{StopTimeout: 40})
	if native.StopTimeout != 40 {
		t.Errorf("native: StopTimeout = %d, want the override 40", native.StopTimeout)
	}

	process := &ProcessPluginConfig{StopTimeout: 20}
	mergeProcessConfig(process, &ProcessPluginConfig{Dir: "api"})
	if process.StopTimeout != 20 {
		t.Errorf("process: undeclared override changed StopTimeout to %d", process.StopTimeout)
	}
	mergeProcessConfig(process, &ProcessPluginConfig{StopTimeout: 40})
	if process.StopTimeout != 40 {
		t.Errorf("process: StopTimeout = %d, want the override 40", process.StopTimeout)
	}
}
