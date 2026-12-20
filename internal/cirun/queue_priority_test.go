//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestHostQueuePriority(t *testing.T) {
	f := newIntakeFixture(t, nil)
	path := filepath.Join(t.TempDir(), "queue.json")
	t.Setenv(queuePolicyEnv, path)
	writeIntakeFile(t, path, fmt.Sprintf(`{"version":1,"repositories":{%q:"high"}}`, f.root))
	r := f.recorded(t, IntakeRequest{})
	if r.QueuePriority != "high" || r.PrioritySource != "repository" {
		t.Fatalf("priority = %+v", r.PriorityAt(r.RequestedAt))
	}
	linked := drainTree(t, r)
	joined := f.submit(t, IntakeRequest{Dir: linked, Priority: "low"})
	if joined.Record == nil || joined.Record.ID != r.ID || joined.Record.QueuePriority != "high" {
		t.Fatalf("join changed original priority: %+v", joined)
	}
	if p := r.PriorityAt(r.RequestedAt.Add(15 * time.Minute)); p.Effective != "urgent" || p.Base != "high" {
		t.Fatalf("aging = %+v", p)
	}
	for _, tt := range []struct{ common, request, profile, base, source string }{
		{r.CommonDir, "urgent", "low", "urgent", "request"},
		{r.CommonDir, "", "low", "low", "profile"},
		{r.CommonDir, "", "", "high", "repository"},
		{filepath.Join(f.root, "other", ".git"), "", "", "normal", "default"},
	} {
		rec := QueueRequestRecord{CommonDir: tt.common}
		if err := rec.setPriority(tt.request, tt.profile); err != nil || rec.QueuePriority != tt.base || rec.PrioritySource != tt.source {
			t.Fatalf("%+v: %+v, %v", tt, rec.PriorityAt(time.Now()), err)
		}
	}
}

func TestInvalidHostQueuePriority(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy")
	t.Setenv(queuePolicyEnv, path)
	if _, err := repositoryPriority(""); err == nil {
		t.Fatal("accepted missing policy")
	}
	for _, input := range []string{
		`{"version":1,"repositories":null}`,
		`{"version":1,"repositories":{"relative":"low"}}`,
		`{"version":1,"repositories":{"/a":"urgent"}}`,
		`{"version":1,"repositories":{"/a":"low","/a":"high"}}`,
		`{"version":1,"repositories":{}}{}`,
		`{"version":1,"repositories":{},"extra":1}`,
		`{"version":2,"repositories":{}}`,
	} {
		writeIntakeFile(t, path, input)
		if _, err := repositoryPriority(""); err == nil {
			t.Errorf("accepted %s", input)
		}
	}
	f := newIntakeFixture(t, nil)
	wantRefusal(t, f.submit(t, IntakeRequest{}), ReasonInvalidRequest)
}
