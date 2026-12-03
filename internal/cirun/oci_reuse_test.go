package cirun

import (
	"context"
	"errors"
	"testing"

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
	measureOCIReuseIdentity = func(context.Context, string, config.CIOCI) (ociexec.ReuseIdentity, error) {
		return ociexec.ReuseIdentity{}, errors.New("unavailable")
	}
	if _, err := ociReuseFor(context.Background(), root, step); err == nil {
		t.Fatal("unavailable identity accepted")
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
