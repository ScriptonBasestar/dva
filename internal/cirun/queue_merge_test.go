//go:build darwin || linux

package cirun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const hostCumulative = `{"version":1,"queue_required_policy":"cumulative"}`

// hostMerge points the device policy at a fresh directory and writes the merge
// default. An empty body leaves the file missing.
func hostMerge(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	policy := filepath.Join(dir, "priorities.json")
	writeIntakeFile(t, policy, `{"version":1,"repositories":{}}`)
	t.Setenv(queuePolicyEnv, policy)
	path := filepath.Join(dir, queueMergeFile)
	if body != "" {
		writeIntakeFile(t, path, body)
	}
	return path
}

func (f targetFixture) declare(t *testing.T, old, next string) {
	t.Helper()
	path := filepath.Join(f.dev, "dva.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("fixture has no %q", old)
	}
	writeTreeFile(t, path, strings.Replace(string(data), old, next, 1))
}

func (f targetFixture) landed(t *testing.T, base, head string) QueueRequestRecord {
	t.Helper()
	f.integrate(t, head)
	return f.recorded(t, IntakeRequest{Dir: f.dev, Head: head, Base: base, QueueIntent: QueueIntent{QueuePurpose: "required"}})
}

func TestHostRequiredPolicyFile(t *testing.T) {
	for name, tc := range map[string]struct{ body, want, err string }{
		"missing":   {},
		"enabled":   {body: hostCumulative, want: "cumulative"},
		"version":   {body: `{"version":2,"queue_required_policy":"cumulative"}`, err: "expected version 1"},
		"value":     {body: `{"version":1,"queue_required_policy":"all"}`, err: "expected version 1"},
		"unknown":   {body: `{"version":1,"queue_required_policy":"cumulative","x":1}`, err: "expected version 1"},
		"duplicate": {body: `{"version":1,"version":1,"queue_required_policy":"cumulative"}`, err: queueMergeFile},
		"not json":  {body: "cumulative", err: queueMergeFile},
	} {
		t.Run(name, func(t *testing.T) {
			hostMerge(t, tc.body)
			got, err := hostRequiredPolicy()
			if got != tc.want || (err != nil) != (tc.err != "") || err != nil && !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("policy %q, error %v", got, err)
			}
		})
	}
	path := hostMerge(t, "")
	real := filepath.Join(t.TempDir(), "real.json")
	writeIntakeFile(t, real, hostCumulative)
	if err := os.Symlink(real, path); err != nil {
		t.Fatal(err)
	}
	if _, err := hostRequiredPolicy(); err == nil {
		t.Fatal("symlink accepted")
	}
}

func TestHostPolicyMergesUndeclaredRange(t *testing.T) {
	hostMerge(t, hostCumulative)
	f := newTargetFixture(t)
	a, b := f.commit(t, f.dev, "a"), f.commit(t, f.dev, "b")
	first := f.landed(t, a, b)
	c := f.commit(t, f.dev, "c")
	second := f.landed(t, b, c)
	f.wantReplaced(t, first.ID, second.ID)
	if second.Base != a || second.Head != c || second.HostRequiredPolicy != "cumulative" {
		t.Fatalf("range %s..%s policy %q", second.Base, second.Head, second.HostRequiredPolicy)
	}
	// An explicitly pinned request keeps its own range.
	d := f.commit(t, f.dev, "d")
	f.integrate(t, d)
	pin := f.recorded(t, IntakeRequest{Dir: f.dev, Head: d, Base: c, Policy: "all", QueueIntent: QueueIntent{QueuePurpose: "required"}})
	if pin.Base != c || pin.HostRequiredPolicy != "" || f.record(t, second.ID).State != RequestPending {
		t.Fatalf("pinned request changed: %+v", pin)
	}
}

func TestHostPolicyKeepsOtherRequests(t *testing.T) {
	const declared = "queue_policy: latest-pending"
	for name, tc := range map[string]struct {
		host, old, next string
	}{
		"missing file":     {},
		"declared all":     {host: hostCumulative, old: declared, next: "queue_required_policy: all"},
		"declared latest":  {host: hostCumulative, old: declared, next: "queue_required_policy: latest-pending"},
		"optional all":     {host: hostCumulative, old: declared, next: "queue_policy: all"},
		"base independent": {host: hostCumulative, old: declared, next: declared + "\n      queue_base_independent: true"},
	} {
		t.Run(name, func(t *testing.T) {
			hostMerge(t, tc.host)
			f := newTargetFixture(t)
			if tc.old != "" {
				f.declare(t, tc.old, tc.next)
			}
			a, b := f.commit(t, f.dev, "a"), f.commit(t, f.dev, "b")
			f.landed(t, a, b)
			c := f.commit(t, f.dev, "c")
			if got := f.landed(t, b, c); got.Base != b || got.HostRequiredPolicy != "" {
				t.Fatalf("base %s policy %q", got.Base, got.HostRequiredPolicy)
			}
		})
	}
}

// Requests without a landed range keep the undeclared behavior. They are not
// demoted to all, unlike a profile that declares cumulative itself.
func TestHostPolicyNeedsLandedRange(t *testing.T) {
	hostMerge(t, hostCumulative)
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	baseless := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	b := f.commit(t, f.dev, "not landed")
	pending := f.recorded(t, IntakeRequest{Dir: f.dev, Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	for _, r := range []QueueRequestRecord{baseless, pending} {
		if r.HostRequiredPolicy != "" || r.QueuePolicy != "latest-pending" {
			t.Fatalf("host %q queue %q", r.HostRequiredPolicy, r.QueuePolicy)
		}
	}
}

// A row recorded before the device default existed cannot prove the union.
func TestHostPolicySkipsEarlierRecord(t *testing.T) {
	path := hostMerge(t, "")
	f := newTargetFixture(t)
	a, b := f.commit(t, f.dev, "a"), f.commit(t, f.dev, "b")
	first := f.landed(t, a, b)
	writeIntakeFile(t, path, hostCumulative)
	c := f.commit(t, f.dev, "c")
	second := f.landed(t, b, c)
	if second.Base != b || f.record(t, first.ID).State != RequestPending {
		t.Fatalf("earlier record folded into %s..%s", second.Base, second.Head)
	}
}

func TestHostPolicyInvalidFileRejects(t *testing.T) {
	hostMerge(t, `{"version":1}`)
	f := newTargetFixture(t)
	a, b := f.commit(t, f.dev, "a"), f.commit(t, f.dev, "b")
	f.integrate(t, b)
	res := f.submit(t, IntakeRequest{Dir: f.dev, Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	if res.Intake == IntakeRecorded || !strings.Contains(res.Detail, queueMergeFile) {
		t.Fatalf("invalid file accepted: %+v", res)
	}
}

// A caller that only wants mergeable work asks for it, so nothing is queued
// when the device or the profile would keep the range alone.
func TestRequireCumulative(t *testing.T) {
	const declared = "queue_policy: latest-pending"
	for name, tc := range map[string]struct {
		host, next string
		unlanded   bool
		noBase     bool
		want       bool
	}{
		"device default":      {host: hostCumulative, want: true},
		"declared cumulative": {next: "queue_required_policy: cumulative", want: true},
		"no default":          {},
		"declared all":        {host: hostCumulative, next: "queue_required_policy: all"},
		"not landed":          {host: hostCumulative, unlanded: true},
		"no base":             {host: hostCumulative, noBase: true},
	} {
		t.Run(name, func(t *testing.T) {
			hostMerge(t, tc.host)
			f := newTargetFixture(t)
			if tc.next != "" {
				f.declare(t, declared, tc.next)
			}
			in := IntakeRequest{Dir: f.dev, Base: f.commit(t, f.dev, "a"), Head: f.commit(t, f.dev, "b"),
				QueueIntent: QueueIntent{QueuePurpose: "required"}, RequireCumulative: true}
			if !tc.unlanded {
				f.integrate(t, in.Head)
			}
			if tc.noBase {
				in.Base = ""
			}
			res := f.submit(t, in)
			if (res.Intake == IntakeRecorded) != tc.want || !tc.want && !strings.Contains(res.Detail, "--require-cumulative") {
				t.Fatalf("intake %+v, want recorded %v", res, tc.want)
			}
		})
	}
}
