package config

import (
	"encoding/json"
	"testing"
)

func TestUnverifiedExitCodes(t *testing.T) {
	const base = "ci:\n  profiles:\n    full:\n      timeout: 1m\n      steps:\n        - name: native\n          run: true\n          unverified_exit_codes: "
	if err := loadCIConfig(t, base+"[3, 4]\n"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"null", "[]", "[0]", "[-1]", "[124]", "[3, 3]", "[3.5]", "[3, null]", "[3]\n          child_ci: independent-root"} {
		if err := loadCIConfig(t, base+v+"\n"); err == nil {
			t.Errorf("accepted %s", v)
		}
	}
	for _, raw := range []string{`{"unverified_exit_codes":[0]}`, `{"unverified_exit_codes":null}`, `{"unverified_exit_codes":[3],"oci":{}}`} {
		var step CIStep
		if err := json.Unmarshal([]byte(raw), &step); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
