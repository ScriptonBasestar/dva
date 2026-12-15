package cirun

import (
	"reflect"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestSelectionKeepsDirectAdmissionAndBudget(t *testing.T) {
	t.Setenv("DVA_RESOURCE_POLICY", "policy")
	profile := config.CIProfile{Timeout: "10m", Admission: &config.CIAdmission{Class: "light", Priority: "interactive", WaitTimeout: "5m"}}
	for _, name := range []string{"dev", "commit"} {
		ordinary := DirectPlan(name, profile)
		selected := DirectPlan(name+".selection.0123456789abcdef0123456789abcdef", profile)
		if !reflect.DeepEqual(ordinary, selected) {
			t.Fatalf("%s selection changed dispatch: %#v %#v", name, ordinary, selected)
		}
	}
}
