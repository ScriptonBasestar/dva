package cirun

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun/ociexec"
	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestOCIReuseKeyBindsMeasuredIdentityAndConfig(t *testing.T) {
	root, step := reuseFixture(t)
	step.OCI = &config.CIOCI{Image: "sha256:image", Source: "source", Argv: []string{"run"}}
	step.Reuse = &config.CIReuse{Scope: "repository", Inputs: []string{"source"}, MaxAge: "1h"}
	identity := ociexec.ReuseIdentity{DockerBinary: "/docker", DockerSHA256: "bin", Endpoint: "socket",
		DaemonID: "daemon", ImageID: "image", InputSHA256: "source"}
	original := measureOCIReuseIdentity
	t.Cleanup(func() { measureOCIReuseIdentity = original })
	measureOCIReuseIdentity = func(context.Context, string, config.CIOCI) (ociexec.ReuseIdentity, error) {
		return identity, nil
	}
	first, err := ociReuseFor(context.Background(), root, step)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*ociexec.ReuseIdentity){
		"source":   func(v *ociexec.ReuseIdentity) { v.InputSHA256 = "changed" },
		"image":    func(v *ociexec.ReuseIdentity) { v.ImageID = "changed" },
		"docker":   func(v *ociexec.ReuseIdentity) { v.DockerSHA256 = "changed" },
		"daemon":   func(v *ociexec.ReuseIdentity) { v.DaemonID = "changed" },
		"endpoint": func(v *ociexec.ReuseIdentity) { v.Endpoint = "changed" },
		"kernel":   func(v *ociexec.ReuseIdentity) { v.KernelVersion = "changed" },
	} {
		t.Run(name, func(t *testing.T) {
			before := identity
			mutate(&identity)
			t.Cleanup(func() { identity = before })
			changed, err := ociReuseFor(context.Background(), root, step)
			if err != nil || first.key == changed.key {
				t.Fatalf("identity changed without new key: %v", err)
			}
		})
	}
	step.OCI.Argv = []string{"different"}
	changed, err := ociReuseFor(context.Background(), root, step)
	if err != nil || first.key == changed.key {
		t.Fatalf("command changed without new key: %v", err)
	}
	step.OCI.Argv = []string{"run"}
	step.Timeout = "30s"
	changed, err = ociReuseFor(context.Background(), root, step)
	if err != nil || first.key == changed.key {
		t.Fatalf("timeout changed without new key: %v", err)
	}
	measureOCIReuseIdentity = func(context.Context, string, config.CIOCI) (ociexec.ReuseIdentity, error) {
		return ociexec.ReuseIdentity{}, errors.New("unavailable")
	}
	if _, err := ociReuseFor(context.Background(), root, step); err == nil {
		t.Fatal("unavailable identity accepted")
	}
}

func TestOCIReusableStepMissHitAndFailures(t *testing.T) {
	root, step := reuseFixture(t)
	step.OCI = &config.CIOCI{Image: "sha256:image", Source: "source", Argv: []string{"run"}}
	step.Reuse = &config.CIReuse{Scope: "repository", Inputs: []string{"source"}, MaxAge: "1h"}
	identity := ociexec.ReuseIdentity{DockerBinary: "/docker", DockerSHA256: "bin",
		Endpoint: "socket", DaemonID: "daemon", ImageID: "image", InputSHA256: "one"}
	measureBefore, executeBefore := measureOCIReuseIdentity, executeReusableOCI
	t.Cleanup(func() { measureOCIReuseIdentity, executeReusableOCI = measureBefore, executeBefore })
	calls, runs := 0, 0
	measureOCIReuseIdentity = func(context.Context, string, config.CIOCI) (ociexec.ReuseIdentity, error) {
		calls++
		return identity, nil
	}
	executeReusableOCI = func(_ context.Context, _ string, step config.CIStep, _ []string, _ int, _ string, _ io.Writer, _ time.Time) (StepReport, error) {
		runs++
		return StepReport{Name: step.Name, Status: "succeeded", OCI: &ociexec.Report{
			DockerBinary: identity.DockerBinary, DockerSHA256: identity.DockerSHA256,
			Endpoint: identity.Endpoint, DaemonID: identity.DaemonID,
			ImageID: identity.ImageID, InputSHA256: identity.InputSHA256}}, nil
	}
	ctx := context.WithValue(context.Background(), reuseRuntimeKey{}, reuseRuntime{runID: "run"})
	run := func() (StepReport, error) {
		return runReusableStep(ctx, root, step, nil, 1, "", io.Discard, time.Now())
	}
	first, err := run()
	if err != nil || runs != 1 || first.Reuse.Disposition != "executed" {
		t.Fatalf("first: %+v %v", first.Reuse, err)
	}
	calls = 0
	second, err := run()
	if err != nil || runs != 1 || calls != 2 || second.Reuse.Disposition != "reused" {
		t.Fatalf("hit: %+v calls=%d runs=%d err=%v", second.Reuse, calls, runs, err)
	}
	plan, err := ociReuseFor(ctx, root, step)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan.cache, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	corrupt, err := run()
	if err != nil || runs != 2 || corrupt.Reuse.Disposition != "executed" {
		t.Fatalf("corrupt record: %+v runs=%d err=%v", corrupt.Reuse, runs, err)
	}
	identity.InputSHA256 = "two"
	changed, err := run()
	if err != nil || runs != 3 || changed.Reuse.Disposition != "executed" {
		t.Fatalf("source changed: %+v runs=%d err=%v", changed.Reuse, runs, err)
	}
	calls = 0
	measureOCIReuseIdentity = func(context.Context, string, config.CIOCI) (ociexec.ReuseIdentity, error) {
		calls++
		if calls == 2 {
			identity.InputSHA256 = "three"
		}
		return identity, nil
	}
	raced, err := run()
	if err != nil || runs != 4 || raced.Reuse.Reason != "oci-identity-changed" {
		t.Fatalf("changed during hit: %+v calls=%d runs=%d err=%v", raced.Reuse, calls, runs, err)
	}
	measureOCIReuseIdentity = func(context.Context, string, config.CIOCI) (ociexec.ReuseIdentity, error) {
		return ociexec.ReuseIdentity{}, errors.New("Docker unavailable")
	}
	bypass, err := run()
	if err != nil || runs != 5 || bypass.Reuse.Disposition != "bypassed" {
		t.Fatalf("unavailable: %+v runs=%d err=%v", bypass.Reuse, runs, err)
	}
}

func TestOCIReuseMatchesActualExecution(t *testing.T) {
	id := ociexec.ReuseIdentity{DockerBinary: "bin", DockerSHA256: "sha", Endpoint: "socket",
		DaemonID: "daemon", ImageID: "image", InputSHA256: "input"}
	report := &ociexec.Report{DockerBinary: "bin", DockerSHA256: "sha", Endpoint: "socket",
		DaemonID: "daemon", ImageID: "image", InputSHA256: "input"}
	if !id.Matches(report) || id.Matches(nil) {
		t.Fatal("matching execution not recognized")
	}
	report.InputSHA256 = "changed"
	if id.Matches(report) {
		t.Fatal("different executed snapshot accepted")
	}
}
