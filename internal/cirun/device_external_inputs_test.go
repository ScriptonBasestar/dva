//go:build darwin || linux

package cirun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestDirectIdentityExternalGit(t *testing.T) {
	f := newQueueFixture(t)
	external := newQueueFixture(t)
	opts := f.options("true")
	opts.Profile.Fresh = true
	opts.Profile.ExternalGitInputs = []config.CIExternalGitInput{{Path: external.root, Base: "HEAD"}}
	ctx := context.Background()
	first, err := directIdentity(ctx, f.root, opts, "profile")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external.root, "input"), []byte("two"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := directIdentity(ctx, f.root, opts, "profile"); err == nil {
		t.Fatal("dirty external checkout accepted")
	}
	for _, args := range [][]string{{"add", "input"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "next"}} {
		if err := runGit(external.root, args...); err != nil {
			t.Fatal(err)
		}
	}
	second, err := directIdentity(ctx, f.root, opts, "profile")
	if err != nil || first == second {
		t.Fatalf("changed external commit must change identity: %v", err)
	}
	opts.Profile.ExternalGitInputs[0].Base = "HEAD~1"
	third, err := directIdentity(ctx, f.root, opts, "profile")
	if err != nil || third == second {
		t.Fatalf("changed external base must change identity: %v", err)
	}
	opts.Profile.ExternalGitInputs[0].Base = "nonexistent"
	if _, err := directIdentity(ctx, f.root, opts, "profile"); err == nil {
		t.Fatal("missing external base accepted")
	}
}

func TestExternalGitDriftDuringManagedRunFails(t *testing.T) {
	f := newQueueFixture(t)
	external := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	opts := f.options("echo changed >> '" + filepath.Join(external.root, "input") + "'")
	opts.ProfileName = "dev"
	opts.Profile.Fresh = true
	opts.Profile.Admission = nil
	opts.Profile.ExternalGitInputs = []config.CIExternalGitInput{{Path: external.root, Base: "HEAD"}}
	report, err := RunDirect(context.Background(), opts, f.request(f.root, 0).Key)
	if err == nil || report.Status == "succeeded" || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("drift must fail the run: status %s, error %v", report.Status, err)
	}
}

func TestUnmanagedExternalGitFailsClosed(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	opts.Profile.Fresh = true
	opts.Profile.ExternalGitInputs = []config.CIExternalGitInput{{Path: f.root, Base: "HEAD"}}
	if _, err := Run(context.Background(), opts); err == nil {
		t.Fatal("unmanaged run accepted external inputs")
	}
	if _, err := Lookup(context.Background(), opts); err == nil {
		t.Fatal("lookup accepted external inputs")
	}
}

func TestExternalGitVerifiedEnvironment(t *testing.T) {
	f := newQueueFixture(t)
	external := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	opts := f.options(`test "$DVA_CI_EXTERNAL_GIT_VERIFIED" = 1`)
	opts.ProfileName = "dev"
	opts.Profile.Fresh = true
	opts.Profile.Admission = nil
	opts.Profile.ExternalGitInputs = []config.CIExternalGitInput{{Path: external.root, Base: "HEAD"}}
	opts.Env = append(opts.Env, "DVA_CI_EXTERNAL_GIT_VERIFIED=forged")
	if _, err := RunDirect(context.Background(), opts, f.request(f.root, 0).Key); err != nil {
		t.Fatalf("verified external input: %v", err)
	}
	opts.Profile.ExternalGitInputs = nil
	opts.Profile.Steps[0].Run = `test -z "$DVA_CI_EXTERNAL_GIT_VERIFIED"`
	if _, err := RunDirect(context.Background(), opts, f.request(f.root, 0).Key); err != nil {
		t.Fatalf("inherited verification must be cleared: %v", err)
	}
	opts.Profile.Steps[0].Environment = map[string]string{config.CIExternalGitVerifiedEnv: "1"}
	if _, err := RunDirect(context.Background(), opts, f.request(f.root, 0).Key); err == nil {
		t.Fatal("step must not set reserved verification environment")
	}
}
