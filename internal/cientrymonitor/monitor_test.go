package cientrymonitor

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunObservesCheckoutWithCleanEnvironmentAndAcceptsPreviousStdin(t *testing.T) {
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	runGit("init", "-q")
	runGit("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial")
	validator := filepath.Join(t.TempDir(), "validator")
	script := "#!/bin/sh\n[ -z \"$DVA_FILE\" ] || exit 4\n[ \"$1 $2 $3\" = 'config validate --json' ] || exit 5\nprintf '%s\\n' '{\"valid\":true,\"warnings\":[]}'\n"
	if err := os.WriteFile(validator, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_FILE", "/outside/checkout")
	prev := `{"schema":"MON-001/v1","device":"mst","repository":"infra-ops","observed_at":"2020-01-01T00:00:00Z","findings":[]}`
	var out, errout bytes.Buffer
	err := Run([]string{"--repo", "infra-ops", "--device", "mst", "--checkout", dir, "--previous", "-", "--events", filepath.Join(dir, "missing")}, strings.NewReader(prev), &out, &errout, validator)
	if err == nil || !strings.Contains(err.Error(), "incomplete observation") {
		t.Fatalf("missing event log: %v", err)
	}
	var got report
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || !got.Observed || got.Guard.Observed {
		t.Fatalf("invalid incomplete report: %s %v", out.String(), err)
	}
	out.Reset()
	err = Run([]string{"--repo", "infra-ops", "--device", "mst", "--checkout", dir,
		"--link", "interaction/PRIVATE=ISSUE-123"}, nil, &out, &errout, validator)
	if err == nil || !strings.Contains(err.Error(), "did not match") || strings.Contains(out.String(), "PRIVATE") {
		t.Fatalf("unmatched link: %v %s", err, out.String())
	}
	var unmatched report
	if err := json.Unmarshal(out.Bytes(), &unmatched); err != nil || !unmatched.Observed ||
		unmatched.UnmatchedLinkCount != 1 || len(unmatched.Findings) != 0 {
		t.Fatalf("unmatched link changed observation: %s %v", out.String(), err)
	}
}

func TestConflictingIssueLinksFailBeforeObservation(t *testing.T) {
	for _, args := range [][]string{
		{"--link", "interaction/check=TASK-2"},
		{"--link", "interaction/check=ISSUE-1"},
		{"--close", "interaction/check"},
	} {
		base := []string{"--repo", "example", "--device", "mst", "--checkout", t.TempDir(),
			"--link", "interaction/check=ISSUE-1"}
		var out, stderr bytes.Buffer
		if err := Run(append(base, args...), nil, &out, &stderr, "dva"); err == nil || out.Len() != 0 {
			t.Fatalf("accepted conflicting link: %v", args)
		}
	}
}

func TestPreviousFindingsAreBoundToObservedBranch(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	git("init", "-q")
	git("-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial")
	git("checkout", "-qb", "dev/example")
	validator := filepath.Join(t.TempDir(), "validator")
	if err := os.WriteFile(validator, []byte("#!/bin/sh\nprintf '%s\\n' '{\"valid\":true,\"warnings\":[]}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, priorBranch      string
		detached, missing      bool
		wantBranch, wantStatus string
	}{
		{"same", "dev/example", false, false, "dev/example", "resolved-candidate"},
		{"other", "master", false, false, "dev/example", ""},
		{"legacy", "", false, false, "dev/example", ""},
		{"missing", "dev/example", false, true, "", "unobserved"},
		{"detached", "dev/example", true, false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.detached {
				git("checkout", "--detach", "-q")
			}
			previous := report{Schema: schema, Device: "mst", Repository: "repo", Branch: tc.priorBranch,
				At: time.Unix(1, 0), Findings: []finding{{Source: "interaction", Name: "ci", Status: "repeat", First: time.Unix(1, 0), Last: time.Unix(1, 0), Count: 1}}}
			data, _ := json.Marshal(previous)
			checkout := dir
			if tc.missing {
				checkout = filepath.Join(dir, "missing")
			}
			var out, stderr bytes.Buffer
			err := Run([]string{"--repo", "repo", "--device", "mst", "--checkout", checkout, "--previous", "-"}, bytes.NewReader(data), &out, &stderr, validator)
			if (err != nil) != tc.missing {
				t.Fatalf("unexpected error: %v", err)
			}
			var got report
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Branch != tc.wantBranch {
				t.Fatalf("unexpected report: %s (%v)", out.String(), err)
			}
			if tc.wantStatus == "" && len(got.Findings) != 0 || tc.wantStatus != "" && (len(got.Findings) != 1 || got.Findings[0].Status != tc.wantStatus) {
				t.Fatalf("unexpected findings: %+v", got.Findings)
			}
		})
	}
}

func TestPreviousStdinLimit(t *testing.T) {
	var out bytes.Buffer
	err := Run([]string{"--repo", "infra-ops", "--device", "mst", "--checkout", ".", "--previous", "-"}, strings.NewReader(strings.Repeat(" ", (4<<20)+1)), &out, &out, "dva")
	if err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("expected limit error, got %v", err)
	}
}

func TestObservationLifecycle(t *testing.T) {
	data := []byte(`{"valid":true,"warnings":[{"category":"ci_entrypoint","message":"PRIVATE","fields":{"source":"interaction","name":"ci-step"}},{"category":"ci_entrypoint","fields":{"source":"interaction","name":"ci-step"}}]}`)
	current, ok := warnings(data)
	if !ok || len(current) != 1 {
		t.Fatal("duplicate or missing candidate")
	}
	var prior []finding
	for i, status := range []string{"new", "repeat", "unobserved", "resolved-candidate"} {
		r := report{Observed: i != 2, At: time.Unix(int64(i+1), 0)}
		if i == 3 {
			current = nil
		}
		if err := reconcile(&r, prior, current, map[string]string{"interaction/ci-step": "ISSUE-793"}); err != nil {
			t.Fatal(err)
		}
		if r.UnmatchedLinkCount != 0 || len(r.Findings) != 1 || r.Findings[0].Status != status || r.Findings[0].Issue != "ISSUE-793" || r.Findings[0].Count != min(i+1, 2) {
			t.Fatalf("%+v", r)
		}
		prior = r.Findings
	}
	for _, bad := range []string{`{}`, `{"valid":true}`, `{"valid":false,"warnings":[]}`, `{"valid":true,"warnings":[{"category":"ci_entrypoint"}]}`} {
		if _, ok := warnings([]byte(bad)); ok {
			t.Fatal("accepted incomplete observation")
		}
	}
}

func TestResolutionRequiresDisposition(t *testing.T) {
	now := time.Now().UTC()
	id := "interaction/ci-step"
	old := finding{Source: "interaction", Name: "ci-step", First: now, Last: now, Count: 2, Status: "resolved-candidate", Issue: "ISSUE-793"}
	prior := []finding{old}
	for _, tc := range []struct{ observed, present, closeable bool }{
		{true, false, true}, {false, false, false}, {true, true, false},
	} {
		r := report{At: now, Observed: tc.observed}
		current := map[string]finding{}
		if tc.present {
			current[id] = finding{Source: old.Source, Name: old.Name}
		}
		if err := reconcile(&r, prior, current, nil); err != nil || len(r.Findings) != 1 || r.Findings[0].Issue != old.Issue {
			t.Fatalf("lost history: %+v %v", r, err)
		}
		if tc.present && (r.Findings[0].Status != "repeat" || r.Findings[0].Count != 3) {
			t.Fatal("recurrence counted as new")
		}
		if err := closeFinding(&r, prior, id); (err == nil) != tc.closeable || (len(r.Findings) == 0) != tc.closeable {
			t.Fatalf("unexpected closure: %+v %v", tc, err)
		}
	}
}

func TestLocalLogRedaction(t *testing.T) {
	input := `{"ts":"2026-12-15T02:00:00Z","reason":"wrapper-unknown","target":"PRIVATE"}
{"ts":"2026-12-15T01:00:00Z","reason":"ci-entrypoint","message":"PRIVATE"}
{"ts":"2026-12-15T03:00:00Z","reason":"PRIVATE"}`
	g := events(strings.NewReader(input))
	data, err := json.Marshal(g)
	if err != nil || !g.Observed || g.Counts["ci-entrypoint"] != 1 || g.Counts["wrapper-unknown"] != 1 || g.From.Hour() != 1 || g.To.Hour() != 3 || strings.Contains(string(data), "PRIVATE") {
		t.Fatalf("invalid summary: %s", data)
	}
	for _, bad := range []string{"", input + "\n{", "{}"} {
		if events(strings.NewReader(bad)).Observed {
			t.Fatal("incomplete log reported as observed")
		}
	}
}

func TestWrapperCausesAreBoundedAndAccountForEveryUnknown(t *testing.T) {
	const prefix = `{"ts":"2026-12-15T01:00:00Z","reason":"wrapper-unknown"`
	lines := []string{prefix + "}", `{"ts":"2026-12-15T01:00:00Z","reason":"ci-entrypoint","wrapper_cause":"dynamic"}`}
	for _, raw := range []string{`"dynamic"`, `"dynamic"`, `"missing"`, `"unsupported-make"`, `"limit"`, `"other"`,
		`"PRIVATE"`, `null`, `42`, `{"PRIVATE":true}`} {
		lines = append(lines, prefix+`,"wrapper_cause":`+raw+"}")
	}
	input := strings.Join(lines, "\n")
	got := events(strings.NewReader(input))
	want := map[string]int{"dynamic": 2, "missing": 1, "unsupported-make": 1, "limit": 1, "other": 1, "unclassified": 5}
	if !got.Observed || got.Counts["wrapper-unknown"] != 11 || !maps.Equal(got.WrapperCauses, want) {
		t.Fatalf("incorrect breakdown: %+v", got)
	}
	if broken := events(strings.NewReader(input + "\n{")); broken.Observed || broken.WrapperCauses != nil {
		t.Fatal("published partial counts from an unreadable log")
	}
}
