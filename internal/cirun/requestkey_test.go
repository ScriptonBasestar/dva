//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// The layout is shared with the asynchronous request intake (TASK-637); this pins it.
func TestRequestKeyDigestLayout(t *testing.T) {
	k := RequestKey{CommonDir: "/r/.git", RelPath: ".", Profile: "a<b", Head: "ABC", ConfigPath: "dva.yml", EnvFiles: []EnvFileState{{".env", true, "e1"}, {"/etc/x.env", false, ""}}}
	got, err := k.Digest()
	if want := sha(`["v2","/r/.git",".","","a<b","abc","dva.yml",[[".env",true,"e1"],["/etc/x.env",false,""]],false]`); err != nil || got != want {
		t.Fatalf("clean digest %s %v, want %s", got, err, want)
	}
	k.Fresh, k.DirtyDigest, k.EnvFiles = true, "d1", nil
	got, err = k.Digest()
	if want := sha(`["v2","/r/.git",".","","a<b","abc","dva.yml",[],true,"dirty:d1"]`); err != nil || got != want {
		t.Fatalf("dirty digest %s %v, want %s", got, err, want)
	}
}

func TestRequestKeyIsSharedAcrossWorktrees(t *testing.T) {
	f := newQueueFixture(t)
	other := f.worktree(t)
	keys := map[string]string{}
	for _, root := range []string{f.root, other} {
		opts := f.options("true")
		opts.Root = root
		a, err := fingerprint(context.Background(), root)
		if err != nil {
			t.Fatal(err)
		}
		k, err := requestKey(context.Background(), root, opts, KeySource{ConfigFile: filepath.Join(root, "dva.yml")}, a)
		if err != nil {
			t.Fatal(err)
		}
		if k.RelPath != "." || k.ConfigPath != "dva.yml" || k.DirtyDigest != "" {
			t.Fatalf("%s: key %+v", root, k)
		}
		keys[root], _ = k.Digest()
	}
	if keys[f.root] != keys[other] {
		t.Fatalf("worktrees on one HEAD got different keys: %v", keys)
	}
	opts := f.options("true")
	opts.Fresh = true
	a, _ := fingerprint(context.Background(), f.root)
	k, err := requestKey(context.Background(), f.root, opts, KeySource{ConfigFile: filepath.Join(f.root, "dva.yml")}, a)
	if d, _ := k.Digest(); err != nil || d == keys[f.root] {
		t.Fatalf("fresh must change the key: %v", err)
	}
	// A gitignored .env is outside the Git digest; its contents key the request.
	envKey := func(root, data string) string {
		t.Helper()
		env := filepath.Join(root, ".env")
		if err := os.WriteFile(env, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		k, err := requestKey(context.Background(), root, f.options("true"), KeySource{ConfigFile: filepath.Join(root, "dva.yml"), EnvFiles: []EnvFileLocation{{Path: env, Present: true}}}, a)
		if err != nil {
			t.Fatal(err)
		}
		if k.EnvFiles[0].Location != ".env" {
			t.Fatalf("env location %q", k.EnvFiles[0].Location)
		}
		d, _ := k.Digest()
		return d
	}
	if envKey(f.root, "A=1\n") == envKey(other, "A=2\n") {
		t.Fatal("worktrees with different .env contents share a key")
	}
	if envKey(f.root, "A=1\n") != envKey(other, "A=1\n") {
		t.Fatal("worktrees with the same .env contents got different keys")
	}
	outside := filepath.Join(t.TempDir(), "dva.yml")
	if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := requestKey(context.Background(), f.root, f.options("true"), KeySource{ConfigFile: outside}, a); err == nil {
		t.Fatal("a config file outside the worktree was keyed")
	}
}

func TestKeyLocationOfWorktrees(t *testing.T) {
	f := newQueueFixture(t)
	other := f.worktree(t)
	common, top, rel, err := KeyLocation(context.Background(), f.root)
	if err != nil || top != f.root || rel != "." {
		t.Fatalf("root: %s %s %s %v", common, top, rel, err)
	}
	sub := filepath.Join(other, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	otherCommon, otherTop, otherRel, err := KeyLocation(context.Background(), sub)
	if err != nil || otherCommon != common || otherTop != other || otherRel != "sub" {
		t.Fatalf("other worktree: %s %s %s %v", otherCommon, otherTop, otherRel, err)
	}
}
