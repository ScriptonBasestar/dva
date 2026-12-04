package ciretry

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestObserverRequiresExactTerminalPass(t *testing.T) {
	const pkg = "example/package"
	const name = "TestExpected/child"
	for _, tt := range []struct {
		name   string
		events []map[string]string
		want   bool
	}{
		{"missing", []map[string]string{{"Package": pkg, "Action": "pass"}}, false},
		{"different child", []map[string]string{{"Package": pkg, "Test": "TestExpected/other", "Action": "pass"}}, false},
		{"skip", []map[string]string{{"Package": pkg, "Test": name, "Action": "skip"}}, false},
		{"exact", []map[string]string{{"Package": pkg, "Test": name, "Action": "pass"}}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := &testObserver{pkg: pkg, test: name, output: &bytes.Buffer{}}
			for _, event := range tt.events {
				b, err := json.Marshal(event)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := o.Write(append(b, '\n')); err != nil {
					t.Fatal(err)
				}
			}
			if o.passed != tt.want || o.invalid {
				t.Fatalf("passed=%t invalid=%t", o.passed, o.invalid)
			}
		})
	}
}

func TestValidateEvidenceFailsClosed(t *testing.T) {
	id := strings.Repeat("a", 32)
	e := evidence{Schema: "dva-ci-retry-evidence/1", ID: id, Root: "/tmp/source", Commit: strings.Repeat("b", 40),
		Check: "integration", Completed: true, Args: []string{"-race", "-tags=integration"},
		Failures: []failure{{Package: "github.com/ScriptonBasestar/dva/internal/integration", Test: "TestConfigEnvGatedCommandsRealBinary/show:_the_terminal_gate_fires_before_sops_runs,_with_no_controlling_terminal_to_satisfy_it"}}}
	if err := validateEvidence(e, id); err != nil {
		t.Fatal(err)
	}
	e.Args = append(e.Args, "-exec=sh")
	if err := validateEvidence(e, id); err == nil {
		t.Fatal("unsafe option accepted")
	}
	e.Args = []string{"-race", "-tags=integration"}
	e.Failures[0].Test = "TestOther"
	if err := validateEvidence(e, id); err == nil {
		t.Fatal("unclassified test accepted")
	}
}
