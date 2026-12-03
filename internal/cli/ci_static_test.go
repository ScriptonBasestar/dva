package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticProviderCopyChecksFingerprint(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source")
	content := []byte("provider fixture")
	if err := os.WriteFile(source, content, 0500); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(content)
	registration := staticRegistration{Executable: source, SHA256: hex.EncodeToString(hash[:])}
	copyDir := t.TempDir()
	path, err := copyStaticProvider(registration, copyDir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(content) {
		t.Fatalf("copied provider %q: %v", got, err)
	}
	registration.SHA256 = strings.Repeat("0", 64)
	if _, err := copyStaticProvider(registration, t.TempDir()); err == nil {
		t.Fatal("mismatched provider accepted")
	}
}

func TestStaticProviderOutputIsBounded(t *testing.T) {
	var b staticLimitedBuffer
	if _, err := b.Write(make([]byte, 1<<20)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write([]byte("x")); err == nil {
		t.Fatal("oversized output accepted")
	}
}

func TestStaticResultBindsCandidateAndFullRequirement(t *testing.T) {
	full := true
	eligible := true
	r := staticProviderResult{Schema: "dva-static-provider/1", Disposition: "passed", Base: "base", Head: "head", SnapshotDigest: strings.Repeat("a", 64), Checks: []string{"lint"}, SkippedChecks: []string{"tests"}, FullRequired: &full, Eligible: &eligible}
	if err := validateStaticResult(r, "base", "head"); err != nil {
		t.Fatal(err)
	}
	if err := validateStaticResult(r, "different", "head"); err == nil {
		t.Fatal("different base accepted")
	}
	r.FullRequired = nil
	if err := validateStaticResult(r, "base", "head"); err == nil {
		t.Fatal("missing full requirement accepted")
	}
	r.FullRequired = &full
	r.Checks = nil
	if err := validateStaticResult(r, "base", "head"); err == nil {
		t.Fatal("missing checks accepted")
	}
}
