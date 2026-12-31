package cli

import (
	"strings"
	"testing"
)

func TestRouteIntakeArguments(t *testing.T) {
	head, base := strings.Repeat("a", 40), strings.Repeat("b", 40)
	pinned := []string{"--head", head, "--base", base}
	for _, tc := range []struct {
		name string
		args []string
		want bool
	}{
		{"local", pinned, true},
		{"remote", append(pinned, "--remote-running", "0", "--remote-pending", "1", "--remote-limit", "2", "--json"), true},
		{"missing count", append(pinned, "--remote-running", "0", "--remote-limit", "2"), false},
		{"negative", append(pinned, "--remote-running", "-1", "--remote-pending", "0", "--remote-limit", "1"), false},
		{"empty policy", append(pinned, "--policy="), false},
		{"duplicate", append(pinned, "--head", base), false},
		{"unknown", append(pinned, "--rerun"), false},
		{"missing base", pinned[:2], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeIntakeArgs(tc.args); got != tc.want {
				t.Fatalf("args %v classified as %t", tc.args, got)
			}
		})
	}
}
