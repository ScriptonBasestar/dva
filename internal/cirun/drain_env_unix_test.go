//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestDrainReclaimedEnv(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"matching", "changed", "ignored", "symlink", "live deletion", "new optional", "runtime link", "runtime link changed input"} {
		t.Run(scenario, func(t *testing.T) {
			spec := "env_file:\n  - {path: .env.example, required: true}\n  - {path: .env, required: false}\n"
			local := scenario == "runtime link" || scenario == "runtime link changed input"
			if local {
				spec = "env_file:\n  files:\n    - {path: .env.example, required: true}\n    - {path: .env, include_in_ci: false}\n"
			}
			f := newIntakeFixture(t, map[string]string{
				config.FileName: spec + intakeConfig,
				".env.example":  "DVA_FIXTURE_VALUE=original\n",
				".gitignore":    ".env\n",
			})
			source := filepath.Join(t.TempDir(), "requester")
			if err := addTree(t.Context(), filepath.Join(f.root, ".git"), source, headOf(t, f.root)); err != nil {
				t.Fatal(err)
			}
			if scenario == "ignored" {
				writeIntakeFile(t, filepath.Join(source, ".env"), "LOCAL_ONLY=1\n")
			}
			if local {
				writeIntakeFile(t, filepath.Join(f.root, ".env"), "LOCAL_ONLY=1\n")
				if err := os.Symlink(filepath.Join(f.root, ".env"), filepath.Join(source, ".env")); err != nil {
					t.Fatal(err)
				}
			}
			rec := f.recorded(t, IntakeRequest{Dir: source})
			if local && (len(rec.EnvFiles) != 1 || rec.EnvFiles[0].Location != ".env.example") {
				t.Fatal("unexpected runtime input in queue identity")
			}
			tree := drainTree(t, rec)
			if scenario == "live deletion" {
				if err := os.Remove(filepath.Join(source, ".env.example")); err != nil {
					t.Fatal(err)
				}
			} else if err := runGit(f.root, "worktree", "remove", source); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(tree, ".env.example")
			switch scenario {
			case "changed", "runtime link changed input":
				writeIntakeFile(t, path, "DVA_FIXTURE_VALUE=changed\n")
			case "new optional":
				writeIntakeFile(t, filepath.Join(tree, ".env"), "NEW_INPUT=1\n")
			case "symlink":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(f.root, ".env.example"), path); err != nil {
					t.Fatal(err)
				}
			}
			dc, _, skip := readDrainConfig(t.Context(), rec, tree, drainTestPolicy())
			if scenario != "matching" && scenario != "runtime link" {
				wantDrainSkip(t, skip, ReasonEnvFileDrift)
				return
			}
			if skip != nil || !slices.Contains(dc.opts.Env, "DVA_FIXTURE_VALUE=original") || slices.Contains(dc.opts.Env, "LOCAL_ONLY=1") {
				t.Fatalf("matching committed input was not applied: skip=%v", skip)
			}
			key, err := drainRekey(rec, dc.envFiles)(Attestation{})
			if err != nil {
				t.Fatal(err)
			}
			if digest, err := key.Digest(); err != nil || digest != rec.Key {
				t.Fatalf("request identity changed: %s, %v", digest, err)
			}
		})
	}
}
