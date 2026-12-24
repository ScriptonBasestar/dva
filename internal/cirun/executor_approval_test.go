//go:build darwin || linux

package cirun

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (f intakeFixture) executorConfig(profile string) executorConfig {
	return executorConfig{"local", f.root, profile, filepath.Join(filepath.Dir(f.store.Dir), "binding.json")}
}

func writeDecisionFile(t *testing.T, path string, v executorObject) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func (f intakeFixture) approvedStart(t *testing.T, profile, key string, input executorObject) executorObject {
	t.Helper()
	c := f.executorConfig(profile)
	writeDecisionFile(t, c.Path, executorObject{"target": c.Target, "root": c.Root, "profile": c.Profile})
	plan, err := c.dispatch(t.Context(), f.store, executorRequest("plan", "", input, ""))
	if err != nil || plan["kind"] != "planned" {
		t.Fatalf("plan: %v %v", plan, err)
	}
	req := executorRequest("start", key, input, "")
	req["plan_ref"], req["plan_digest"], req["approval_ref"] = plan["plan_ref"], plan["plan_digest"], "approved-"+key
	writeDecisionFile(t, c.Path+".approval", executorObject{
		"key": key, "fence": req["fence"], "principal": "uid:" + strconv.Itoa(os.Geteuid()),
		"plan_ref": plan["plan_ref"], "plan_digest": plan["plan_digest"],
		"approval_ref": req["approval_ref"], "expires_at": plan["expires_at"],
	})
	return req
}

func TestExecutorAuthorization(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	input := executorObject{"head": headOf(t, f.root)}
	c := f.executorConfig("full")
	file := c.Path + ".approval"
	first := f.executorCall(t, executorRequest("plan", "", input, ""), "planned")
	req := f.approvedStart(t, "full", "one", input)
	if first["plan_ref"] != req["plan_ref"] || first["plan_digest"] != req["plan_digest"] {
		t.Fatal("plan drift")
	}
	original, err := executorPrivateJSON(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"plan_ref", "plan_digest", "approval_ref"} {
		missing := maps.Clone(req)
		delete(missing, k)
		f.executorCall(t, missing, "denied")
	}
	for k, v := range (executorObject{"principal": "other", "approval_ref": "other", "plan_ref": "other", "plan_digest": strings.Repeat("b", 64), "fence": 8, "key": "other", "extra": "ignored", "expires_at": "2099-01-01T00:00:00Z"}) {
		wrong := maps.Clone(original)
		wrong[k] = v
		writeDecisionFile(t, file, wrong)
		f.executorCall(t, req, "denied")
	}
	expired := maps.Clone(original)
	expired["expires_at"] = "2000-01-01T00:00:00Z"
	writeDecisionFile(t, file, expired)
	f.executorCall(t, req, "expired")
	writeDecisionFile(t, file, original)
	if err = os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	f.executorCall(t, req, "denied")
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	f.executorCall(t, req, "denied")
	writeDecisionFile(t, file, original)
	for _, k := range []string{"plan_ref", "plan_digest"} {
		altered := maps.Clone(req)
		altered[k] = strings.Repeat("c", 64)
		f.executorCall(t, altered, "conflict")
	}
	if rows, err := f.store.List(true); err != nil || len(rows) != 0 {
		t.Fatalf("unauthorized writes %v %v", rows, err)
	}
	accepted := f.executorCall(t, req, "progress")
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if f.executorCall(t, req, "progress")["handle"] != accepted["handle"] {
		t.Fatal("lost replay")
	}
	changed := maps.Clone(req)
	changed["approval_ref"] = "other"
	f.executorCall(t, changed, "conflict")
	if f.executorCall(t, executorRequest("recover", "one", nil, ""), "progress")["handle"] != accepted["handle"] {
		t.Fatal("lost recovery")
	}
}

func TestExecutorPlanExpiryAndReplacement(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	input := executorObject{"head": headOf(t, f.root)}
	req := f.approvedStart(t, "full", "one", input)
	slots, err := filepath.Glob(filepath.Join(f.store.Dir, "executor-plan-*"))
	if err != nil || len(slots) != 1 {
		t.Fatal(slots, err)
	}
	if err = os.WriteFile(slots[0], []byte(strField(req, "plan_ref")+" "+time.Unix(1, 0).UTC().Format(time.RFC3339)), 0600); err != nil {
		t.Fatal(err)
	}
	f.executorCall(t, req, "expired")
	next := f.executorCall(t, executorRequest("plan", "", input, ""), "planned")
	if next["plan_ref"] == req["plan_ref"] || next["plan_digest"] == req["plan_digest"] {
		t.Fatal("renewal reused expired plan")
	}
	f.executorCall(t, req, "conflict")
	if err = os.WriteFile(slots[0], []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	f.executorCall(t, executorRequest("plan", "", input, ""), "unknown")
}

func TestExecutorRechecksBindingAndJoinedGrant(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	c := f.executorConfig("full")
	input := executorObject{"head": headOf(t, f.root)}
	req := f.approvedStart(t, "full", "initial", input)
	writeDecisionFile(t, c.Path, executorObject{"root": c.Root, "target": "swapped", "profile": c.Profile})
	f.executorCall(t, req, "denied")
	req = f.approvedStart(t, "full", "initial", input)
	id := strField(f.executorCall(t, req, "progress"), "handle")
	join := f.approvedStart(t, "full", "joining", input)
	if err := os.Remove(c.Path + ".approval"); err != nil {
		t.Fatal(err)
	}
	f.executorCall(t, join, "denied")
	rec, err := f.store.Get(id)
	if err != nil || rec.LiveJoins == nil || *rec.LiveJoins != 0 {
		t.Fatal("unauthorized join", rec, err)
	}
	f.executorCall(t, executorRequest("recover", "joining", nil, ""), "not_found")
}
