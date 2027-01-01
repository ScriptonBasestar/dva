package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The structs below mirror ce-agent-kit internal/domain
// verification_evidence_v3.go, verification_v3_artifacts.go and
// verification_v3_pipeline.go field for field: CE decodes them with exact
// keys, and the binding digest depends on this field order.

type binding struct {
	SourceCommit     string `json:"sourceCommit"`
	SourceTree       string `json:"sourceTree"`
	TargetCommit     string `json:"targetCommit"`
	BaseCommit       string `json:"baseCommit"`
	PolicyDigest     string `json:"policyDigest"`
	SelectorDigest   string `json:"selectorDigest"`
	ChangedSetDigest string `json:"changedSetDigest"`
	ToolchainDigest  string `json:"toolchainDigest"`
	ConfigDigest     string `json:"configDigest"`
}

type check struct {
	ID               string    `json:"id"`
	InvocationDigest string    `json:"invocationDigest"`
	Result           string    `json:"result"`
	ExitCode         *int      `json:"exitCode"`
	StartedAt        time.Time `json:"startedAt"`
	FinishedAt       time.Time `json:"finishedAt"`
	EventDigest      string    `json:"eventDigest"`
	LogDigest        string    `json:"logDigest"`
}

type report struct {
	SchemaVersion int       `json:"schemaVersion"`
	Kind          string    `json:"kind"`
	RunID         string    `json:"runId"`
	ChangeID      string    `json:"changeId"`
	RepositoryID  string    `json:"repositoryId"`
	Phase         string    `json:"phase"`
	Profile       string    `json:"profile"`
	Binding       binding   `json:"binding"`
	Checks        []check   `json:"checks"`
	Outcome       string    `json:"outcome"`
	StartedAt     time.Time `json:"startedAt"`
	FinishedAt    time.Time `json:"finishedAt"`
}

type expectedCheck struct {
	ID               string `json:"id"`
	InvocationDigest string `json:"invocationDigest"`
}

type expectation struct {
	SchemaVersion int             `json:"schemaVersion"`
	RepositoryID  string          `json:"repositoryId"`
	Phase         string          `json:"phase"`
	Profile       string          `json:"profile"`
	Binding       binding         `json:"binding"`
	Checks        []expectedCheck `json:"checks"`
}

type configFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type toolchainManifest struct {
	SchemaVersion int        `json:"schemaVersion"`
	Tools         []struct{} `json:"tools"`
	Platform      struct {
		OS   string `json:"os"`
		Arch string `json:"arch"`
	} `json:"platform"`
	Environment []struct{} `json:"environment"`
}

type configManifest struct {
	SchemaVersion int          `json:"schemaVersion"`
	Files         []configFile `json:"files"`
}

type event struct {
	SchemaVersion    int       `json:"schemaVersion"`
	Event            string    `json:"event"`
	RunID            string    `json:"runId"`
	CheckID          string    `json:"checkId"`
	InvocationDigest string    `json:"invocationDigest"`
	BindingDigest    string    `json:"bindingDigest"`
	Time             time.Time `json:"time"`
}

type endEvent struct {
	event
	ExitCode    *int   `json:"exitCode"`
	Signal      *int   `json:"signal"`
	Termination string `json:"termination"`
}

// invocation is what one check observed; its digest is the check's
// invocationDigest, so stored evidence matches only the exact run, attempt
// and job GitHub reports at verification time.
type invocation struct {
	SchemaVersion int    `json:"schemaVersion"`
	Kind          string `json:"kind"`
	Repository    string `json:"repository"`
	Workflow      string `json:"workflow"`
	Event         string `json:"event"`
	HeadSHA       string `json:"headSha"`
	RunID         int64  `json:"runId"`
	RunAttempt    int    `json:"runAttempt"`
	JobID         int64  `json:"jobId,omitempty"`
	Job           string `json:"job,omitempty"`
	Jobs          int    `json:"jobs,omitempty"`
}

type observedCheck struct {
	id         string
	invocation []byte
	log        []byte
	started    time.Time
	finished   time.Time
}

const (
	runCheckID   = "github-actions/run"
	jobCheckID   = "github-actions/job/"
	changeIDSeed = "dva-ci-evidence@"

	// The toolchain platform is constant on purpose. The run and job API
	// responses carry no runner image version: labels only repeat runs-on,
	// which configDigest already binds through the workflow file, and
	// runner_name names a machine, not an image.
	observePlatOS = "github-actions"
	observeArch   = "hosted"
)

// canonical encodes like CE: struct field order, no HTML escaping, no newline.
func canonical(value any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

func utcSecond(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func observedChecks(c *candidate, o *observation) ([]observedCheck, error) {
	p := c.policy
	base := invocation{SchemaVersion: 1, Repository: p.GitHubRepository, Workflow: p.Workflow, Event: p.Event, HeadSHA: c.args.sourceSHA, RunID: o.run.ID, RunAttempt: o.run.RunAttempt}
	var checks []observedCheck
	finished := time.Time{}
	for _, job := range o.jobs {
		inv := base
		inv.Kind, inv.JobID, inv.Job = "github-actions-job", job.ID, job.Name
		invRaw, err := canonical(inv)
		if err != nil {
			return nil, err
		}
		logRaw, err := canonical(struct {
			Invocation  invocation `json:"invocation"`
			Status      string     `json:"status"`
			Conclusion  string     `json:"conclusion"`
			StartedAt   time.Time  `json:"startedAt"`
			CompletedAt time.Time  `json:"completedAt"`
		}{inv, job.Status, *job.Conclusion, utcSecond(*job.StartedAt), utcSecond(*job.CompletedAt)})
		if err != nil {
			return nil, err
		}
		checks = append(checks, observedCheck{id: jobCheckID + job.Name, invocation: invRaw, log: logRaw, started: utcSecond(*job.StartedAt), finished: utcSecond(*job.CompletedAt)})
		finished = later(finished, utcSecond(*job.CompletedAt))
	}
	inv := base
	inv.Kind, inv.Jobs = "github-actions-run", len(o.jobs)
	invRaw, err := canonical(inv)
	if err != nil {
		return nil, err
	}
	started := utcSecond(o.run.RunStartedAt)
	if started.After(finished) {
		return nil, fmt.Errorf("run %d started after its jobs finished", o.run.ID)
	}
	logRaw, err := canonical(struct {
		Invocation invocation `json:"invocation"`
		Status     string     `json:"status"`
		Conclusion string     `json:"conclusion"`
		StartedAt  time.Time  `json:"startedAt"`
	}{inv, o.run.Status, *o.run.Conclusion, started})
	if err != nil {
		return nil, err
	}
	checks = append(checks, observedCheck{id: runCheckID, invocation: invRaw, log: logRaw, started: started, finished: finished})
	slices.SortFunc(checks, func(a, b observedCheck) int { return strings.Compare(a.id, b.id) })
	for i := 1; i < len(checks); i++ {
		if checks[i].id == checks[i-1].id {
			return nil, fmt.Errorf("duplicate check ID %q", checks[i].id)
		}
	}
	return checks, nil
}

// bindingFor derives every binding input from S, T and the target policy.
// The manifests are returned so the producer can store them as artifacts.
func bindingFor(c *candidate) (binding, []byte, []byte, error) {
	var tool toolchainManifest
	tool.SchemaVersion, tool.Tools, tool.Environment = 1, []struct{}{}, []struct{}{}
	tool.Platform.OS, tool.Platform.Arch = observePlatOS, observeArch
	toolRaw, err := canonical(tool)
	if err != nil {
		return binding{}, nil, nil, err
	}
	files := []configFile{{Path: c.policy.Workflow, SHA256: digest(c.workflowBlob)}, {Path: policyPath, SHA256: digest(c.policyRaw)}}
	slices.SortFunc(files, func(a, b configFile) int { return strings.Compare(a.Path, b.Path) })
	configRaw, err := canonical(configManifest{SchemaVersion: 1, Files: files})
	if err != nil {
		return binding{}, nil, nil, err
	}
	selectorRaw, err := canonical(configManifest{SchemaVersion: 1, Files: c.selectorFiles})
	if err != nil {
		return binding{}, nil, nil, err
	}
	changed := c.changed
	if changed == nil {
		changed = []string{}
	}
	changedRaw, err := canonical(struct {
		SchemaVersion int      `json:"schemaVersion"`
		Paths         []string `json:"paths"`
	}{1, changed})
	if err != nil {
		return binding{}, nil, nil, err
	}
	b := binding{
		SourceCommit: c.args.sourceSHA, SourceTree: c.sourceTree, TargetCommit: c.args.targetSHA, BaseCommit: c.args.targetSHA,
		PolicyDigest: digest(c.policyRaw), SelectorDigest: digest(selectorRaw), ChangedSetDigest: digest(changedRaw),
		ToolchainDigest: digest(toolRaw), ConfigDigest: digest(configRaw),
	}
	return b, toolRaw, configRaw, nil
}

func uuid4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// produce observes CI, writes a private v3 report directory, and stores it
// with `ce task gate-evidence`, printing CE's JSON answer.
func produce(ctx context.Context, args arguments) ([]byte, error) {
	c, err := loadCandidate(ctx, args, false)
	if err != nil {
		return nil, err
	}
	o, err := observe(ctx, c)
	if err != nil {
		return nil, err
	}
	observed, err := observedChecks(c, o)
	if err != nil {
		return nil, err
	}
	b, toolRaw, configRaw, err := bindingFor(c)
	if err != nil {
		return nil, err
	}
	bindingRaw, err := canonical(b)
	if err != nil {
		return nil, err
	}
	runID, err := uuid4()
	if err != nil {
		return nil, err
	}
	artifacts := map[string][]byte{digest(toolRaw): toolRaw, digest(configRaw): configRaw}
	r := report{SchemaVersion: 3, Kind: "verification-run", RunID: runID, ChangeID: "ce-gate/" + digest([]byte(changeIDSeed + args.sourceSHA))[:32],
		RepositoryID: c.policy.RepositoryID, Phase: "admission", Profile: c.policy.Profile, Binding: b, Outcome: "PASS"}
	zero := 0
	for i, oc := range observed {
		ev := event{SchemaVersion: 1, Event: "BEGIN", RunID: runID, CheckID: oc.id, InvocationDigest: digest(oc.invocation), BindingDigest: digest(bindingRaw), Time: oc.started}
		begin, err := canonical(ev)
		if err != nil {
			return nil, err
		}
		ev.Event, ev.Time = "END", oc.finished
		end, err := canonical(endEvent{event: ev, ExitCode: &zero, Termination: "exited"})
		if err != nil {
			return nil, err
		}
		events := slices.Concat(begin, []byte("\n"), end, []byte("\n"))
		artifacts[digest(events)], artifacts[digest(oc.log)] = events, oc.log
		r.Checks = append(r.Checks, check{ID: oc.id, InvocationDigest: digest(oc.invocation), Result: "PASS", ExitCode: &zero,
			StartedAt: oc.started, FinishedAt: oc.finished, EventDigest: digest(events), LogDigest: digest(oc.log)})
		if i == 0 || oc.started.Before(r.StartedAt) {
			r.StartedAt = oc.started
		}
		r.FinishedAt = later(r.FinishedAt, oc.finished)
	}
	reportRaw, err := canonical(r)
	if err != nil {
		return nil, err
	}
	dir, cleanup, err := privateTempDir("dva-ci-evidence-")
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if err := os.Mkdir(filepath.Join(dir, "artifacts"), 0o700); err != nil {
		return nil, err
	}
	for name, raw := range artifacts {
		if err := os.WriteFile(filepath.Join(dir, "artifacts", name), raw, 0o600); err != nil {
			return nil, err
		}
	}
	reportPath := filepath.Join(dir, "report.json")
	if err := os.WriteFile(reportPath, reportRaw, 0o600); err != nil {
		return nil, err
	}
	out, err := runCE(ctx, args.sourceDir, "task", "gate-evidence", "--report", reportPath, "--json")
	if err != nil {
		return nil, err
	}
	var stored struct {
		EvidenceID string `json:"evidenceId"`
		Outcome    string `json:"outcome"`
	}
	if err := json.Unmarshal(out, &stored); err != nil {
		return nil, fmt.Errorf("ce task gate-evidence returned malformed JSON: %w", err)
	}
	if stored.EvidenceID != digest(reportRaw) || stored.Outcome != "PASS" {
		return nil, fmt.Errorf("ce stored evidence %s/%s, expected %s/PASS", stored.EvidenceID, stored.Outcome, digest(reportRaw))
	}
	return bytes.TrimSpace(out), nil
}

// verify is the integration-ci-verifier: a fresh GitHub observation and the
// target's policy define the expectation; CE compares it with the stored
// evidence and returns the verdict.
func verify(ctx context.Context, args arguments) ([]byte, int, error) {
	c, err := loadCandidate(ctx, args, true)
	if err != nil {
		return nil, 0, err
	}
	o, err := observe(ctx, c)
	if err != nil {
		return nil, 0, err
	}
	observed, err := observedChecks(c, o)
	if err != nil {
		return nil, 0, err
	}
	b, _, _, err := bindingFor(c)
	if err != nil {
		return nil, 0, err
	}
	e := expectation{SchemaVersion: 1, RepositoryID: c.policy.RepositoryID, Phase: "admission", Profile: c.policy.Profile, Binding: b}
	for _, oc := range observed {
		e.Checks = append(e.Checks, expectedCheck{ID: oc.id, InvocationDigest: digest(oc.invocation)})
	}
	raw, err := canonical(e)
	if err != nil {
		return nil, 0, err
	}
	dir, cleanup, err := privateTempDir("dva-ci-expect-")
	if err != nil {
		return nil, 0, err
	}
	defer cleanup()
	for _, root := range []string{args.sourceDir, "."} {
		abs, err := filepath.Abs(root)
		if err == nil {
			abs, err = filepath.EvalSymlinks(abs)
		}
		if err != nil {
			return nil, 0, err
		}
		if rel, err := filepath.Rel(abs, dir); err == nil && !strings.HasPrefix(rel, "..") {
			return nil, 0, errors.New("the expectation directory must lie outside the source and target checkouts")
		}
	}
	expectPath := filepath.Join(dir, "expectation.json")
	if err := os.WriteFile(expectPath, raw, 0o600); err != nil {
		return nil, 0, err
	}
	out, code, err := runCEVerdict(ctx, "", "validate", "gate-evidence", "--evidence-id", args.evidenceID, "--expect", expectPath, "--json")
	if err != nil {
		return nil, 0, err
	}
	var v struct {
		SchemaVersion int    `json:"schemaVersion"`
		Status        string `json:"status"`
		Reason        string `json:"reason"`
		EvidenceID    string `json:"evidenceId"`
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil || dec.More() {
		return nil, 0, fmt.Errorf("ce validate gate-evidence returned a malformed verdict: %v", err)
	}
	want, known := map[string]int{"ready": 0, "not_ready": 1, "unavailable": 2}[v.Status]
	if v.SchemaVersion != 1 || !known || want != code || v.EvidenceID != args.evidenceID || v.Reason == "" {
		return nil, 0, fmt.Errorf("ce validate gate-evidence verdict %s/%s (exit %d) is inconsistent", v.Status, v.Reason, code)
	}
	if v.Status == "unavailable" {
		return nil, 0, fmt.Errorf("evidence %s is unavailable: %s", args.evidenceID, v.Reason)
	}
	verdict, err := canonical(v)
	if err != nil {
		return nil, 0, err
	}
	return verdict, code, nil
}

// privateTempDir creates a 0700 temporary directory and returns its
// symlink-free path. CE refuses report and expectation paths with a symlink
// ancestor (ce-agent-kit verification_v3_paths.go rejectSymlinkAncestors), and
// the default TMPDIR can sit under one (macOS /var -> private/var).
func privateTempDir(prefix string) (string, func(), error) {
	created, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(created) }
	resolved, err := filepath.EvalSymlinks(created)
	if err != nil {
		cleanup()
		return "", nil, fmt.Errorf("resolve temporary directory: %w", err)
	}
	return resolved, cleanup, nil
}

func runCE(ctx context.Context, dir string, args ...string) ([]byte, error) {
	out, code, err := runCEVerdict(ctx, dir, args...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("ce %s exited %d", strings.Join(args, " "), code)
	}
	return out, nil
}

// runCEVerdict runs the installed ce in dir (empty: the working directory) and returns
// stdout and the exit status; ce's stderr is passed through.
func runCEVerdict(ctx context.Context, dir string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, "ce", args...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out, 0, nil
	case errors.As(err, &exit):
		return out, exit.ExitCode(), nil
	default:
		return nil, 0, fmt.Errorf("cannot run ce %s: %w", args[0], err)
	}
}
