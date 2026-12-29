//go:build darwin || linux || freebsd || netbsd || openbsd

package federation

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStorePolicyAndSignedPass(t *testing.T) {
	const origin = "https://example.invalid/repo.git"
	repo, operator := t.TempDir(), t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "--local", "remote.origin.url", origin}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(operator, "aws")
	// Return the same object for every GET to exercise the signed key check.
	script := `#!/bin/sh
if [ "$3" = "-" ]; then
	cat > receipt
else
	cat receipt
fi
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(operator, "private")
	if err := os.WriteFile(keyFile, []byte(base64.StdEncoding.EncodeToString(private)), 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(operator, "policy.json")
	policy := map[string]any{
		"repository": origin, "environment": "go-linux", "target": "develop", "policy": "team-v1",
		"trusted_public_keys": []string{base64.StdEncoding.EncodeToString(public)},
		"s3":                  S3Store{AWSCLI: cli, Endpoint: "https://storage.example.invalid", Bucket: "ci-receipts"},
	}
	load := func() (*Client, error) {
		t.Helper()
		data, err := json.Marshal(policy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return LoadStore(path, repo)
	}
	reader, err := load()
	if err != nil || !reader.IsStore() || reader.CanPublish() {
		t.Fatalf("read-only policy: %v", err)
	}
	if _, err := Load(path, repo); err == nil {
		t.Fatal("coordinator accepted a store policy")
	}
	policy["signing_key_file"] = keyFile
	writer, err := load()
	if err != nil || !writer.CanPublish() {
		t.Fatalf("publisher policy: %v", err)
	}
	ctx := context.Background()
	key := strings.Repeat("a", 64)
	payload := []byte("verified")
	if err := reader.WriteStore(ctx, key, payload); err == nil {
		t.Fatal("reader published a receipt")
	}
	if err := writer.WriteStore(ctx, key, payload); err != nil {
		t.Fatal(err)
	}
	got, err := reader.ReadStore(ctx, key)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("read stored evidence: %v", err)
	}
	if _, err := reader.ReadStore(ctx, strings.Repeat("b", 64)); err == nil {
		t.Fatal("accepted a receipt for another verification")
	}
	encoded, err := writer.store.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reader.verify(encoded, key, "pass", 1); err == nil {
		t.Fatal("accepted an S3 receipt as coordinator evidence")
	}
	for _, tc := range []struct {
		name, signedKey, outcome string
	}{
		{"coordinator", key, "pass"},
		{"failed", storeSigningKey(key), "fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := writer.sign(tc.signedKey, strings.Repeat("c", 32), tc.outcome, 1, payload)
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.store.Put(ctx, key, encoded); err != nil {
				t.Fatal(err)
			}
			if _, err := reader.ReadStore(ctx, key); err == nil {
				t.Fatal("accepted incompatible evidence")
			}
		})
	}
	for _, field := range []string{"endpoint", "token_file", "extra"} {
		policy[field] = nil
		if _, err := load(); err == nil {
			t.Fatalf("accepted forbidden field %s", field)
		}
		delete(policy, field)
	}
	policy["trusted_public_keys"] = []string{}
	if _, err := load(); err == nil {
		t.Fatal("accepted an empty trust list")
	}
	policy["trusted_public_keys"] = []string{base64.StdEncoding.EncodeToString(public)}
	inside := filepath.Join(repo, "aws")
	if err := os.WriteFile(inside, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(operator, "linked-aws")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	policy["s3"] = S3Store{AWSCLI: link, Endpoint: "https://storage.example.invalid", Bucket: "ci-receipts"}
	if _, err := load(); err == nil {
		t.Fatal("accepted an executable inside the checkout")
	}
}
