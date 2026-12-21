//go:build darwin || linux || freebsd || netbsd || openbsd

package federation

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLoadPolicyBindsCheckoutAndProtectsInputs(t *testing.T) {
	const origin = "https://example.invalid/repo.git"
	operator := t.TempDir()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "--local", "remote.origin.url", origin}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("initialize checkout: %v, %s", err, output)
		}
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	const token = "fake-test-token"
	key := filepath.Join(operator, "private")
	tokenPath := filepath.Join(operator, "token")
	if err := os.WriteFile(key, []byte(base64.StdEncoding.EncodeToString(private)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenPath, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(operator, "policy.json")
	valid := Policy{
		Endpoint: "https://example.invalid/api/v1/verification/coordinate", Repository: origin,
		Environment: "go-linux", Policy: "policy-1", Target: "develop", TokenFile: tokenPath,
		SigningKeyFile: key, TrustedPublicKeys: []string{base64.StdEncoding.EncodeToString(public)},
	}
	writePolicy := func(path string, p Policy) {
		t.Helper()
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writePolicy(path, valid)
	client, err := Load(path, repo)
	if err != nil || client.Repository != origin || client.Environment != valid.Environment {
		t.Fatalf("valid policy rejected: %v", err)
	}
	for _, test := range []struct {
		name   string
		change func(*Policy)
	}{
		{"different repository", func(p *Policy) { p.Repository = "other" }},
		{"insecure endpoint", func(p *Policy) { p.Endpoint = "http://example.invalid/api/v1/verification/coordinate" }},
		{"untrusted signer", func(p *Policy) { p.TrustedPublicKeys = nil }},
		{"relative token path", func(p *Policy) { p.TokenFile = "token" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			policy := valid
			test.change(&policy)
			writePolicy(path, policy)
			if _, err := Load(path, repo); err == nil {
				t.Fatal("unsafe policy accepted")
			}
		})
	}
	writePolicy(path, valid)
	if err := os.Chmod(tokenPath, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, repo); err == nil {
		t.Fatal("world-readable bearer token accepted")
	}
	if err := os.Chmod(tokenPath, 0600); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(repo, "secret")
	if err := os.WriteFile(inside, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(operator, "linked-token")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	valid.TokenFile = link
	writePolicy(path, valid)
	if _, err := Load(path, repo); err == nil {
		t.Fatal("token symlinked into checkout accepted")
	}
	insidePolicy := filepath.Join(repo, "policy.json")
	writePolicy(insidePolicy, valid)
	if _, err := Load(insidePolicy, repo); err == nil {
		t.Fatal("policy in checkout accepted")
	}
}
