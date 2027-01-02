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
	if p := r.PriorityAt(r.RequestedAt.Add(15 * time.Minute)); p.Effective != "high" || p.Base != "high" {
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

func TestPurposePriority(t *testing.T) {
	f := newIntakeFixture(t, nil)
	path := filepath.Join(t.TempDir(), "priorities.json")
	t.Setenv(queuePolicyEnv, path)
	t.Setenv(priorityPolicyEnv, "purpose")
	t.Setenv(optionalLoadPolicy, "queue")
	writeIntakeFile(t, path, fmt.Sprintf(`{"version":1,"repositories":{%q:"low"}}`, f.root))
	r := f.recorded(t, IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "required"}})
	if r.QueuePriority != "high" || r.PrioritySource != "purpose" {
		t.Fatalf("required intake = %+v", r.PriorityAt(r.RequestedAt))
	}
	writeIntakeFile(t, path, fmt.Sprintf(`{"version":1,"repositories":{%q:"high"}}`, f.root))
	for _, tt := range []struct{ purpose, name, request, profile, base, source string }{
		{"required", "full", "low", "", "low", "request"},
		{"required", "full", "", "urgent", "high", "purpose"},
		{"required", "audit", "", "low", "high", "purpose"},
		{"optional", "audit", "", "", "low", "purpose"},
		{"optional", "full", "", "", "low", "purpose"},
		{"optional", "full", "", "high", "high", "profile"},
		{"optional", "dev", "", "", "high", "repository"},
		{"user", "full", "", "", "high", "purpose"},
		{"user", "full", "low", "", "low", "request"},
		{"", "full", "", "", "high", "repository"},
	} {
		rec := QueueRequestRecord{Profile: tt.name, CommonDir: r.CommonDir, QueueIntent: QueueIntent{QueuePurpose: tt.purpose}}
		if err := rec.setPriority(tt.request, tt.profile); err != nil || rec.QueuePriority != tt.base || rec.PrioritySource != tt.source {
			t.Fatalf("%+v: %+v, %v", tt, rec.PriorityAt(time.Now()), err)
		}
	}
	t.Setenv(priorityPolicyEnv, "standard")
	if err := r.setPriority("", "low"); err != nil || r.QueuePriority != "low" {
		t.Fatalf("standard precedence: %+v, %v", r, err)
	}
	t.Setenv(priorityPolicyEnv, "invalid")
	if err := r.setPriority("urgent", ""); err == nil {
		t.Fatal("invalid policy accepted")
	}
}
