package config

import "testing"

func TestLifecycleCIReaderFloor(t *testing.T) {
	for _, ci := range []*CIConfig{
		{Stages: []CIStageBinding{{Event: "commit", Stage: "commit", Profile: "fast"}}},
		{Profiles: map[string]CIProfile{"fast": {EndToEndTimeout: "1m"}}},
	} {
		for _, version := range []string{"", "0.5.2", "0.6.0", "0.6.1"} {
			cfg := Config{Version: version, CI: ci}
			wantOK := version == "0.6.0" || version == "0.6.1"
			if err := cfg.validateCIReaderFloor(); (err == nil) != wantOK {
				t.Errorf("version %q: got error %v, want success %t", version, err, wantOK)
			}
		}
	}
	legacy := Config{CI: &CIConfig{Profiles: map[string]CIProfile{"fast": {Timeout: "1m"}}}}
	if err := legacy.validateCIReaderFloor(); err != nil {
		t.Fatal(err)
	}
}
