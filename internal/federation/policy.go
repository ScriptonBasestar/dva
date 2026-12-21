package federation

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Policy binds a specific repository and equivalent execution environment to
// an operator-managed coordinator. The policy, token and signing key are private
// files outside the repository. Public keys identify trusted result producers.
type Policy struct {
	Endpoint          string   `json:"endpoint"`
	Repository        string   `json:"repository"`
	Environment       string   `json:"environment"`
	Policy            string   `json:"policy"`
	Target            string   `json:"target"`
	TokenFile         string   `json:"token_file"`
	SigningKeyFile    string   `json:"signing_key_file"`
	TrustedPublicKeys []string `json:"trusted_public_keys"`
}

// Load reads an operator-managed policy and binds it to the checkout's origin.
// Environment, Policy and Target are canonical operator-provided identities
// that callers must include in the verification key.
func Load(path, root string) (*Client, error) {
	if !filepath.IsAbs(path) || !filepath.IsAbs(root) {
		return nil, errors.New("federation requires absolute policy and repository paths")
	}
	top, origin, err := checkoutIdentity(root)
	if err != nil {
		return nil, err
	}
	data, err := readOperatorFile(path, top)
	if err != nil {
		return nil, fmt.Errorf("read federation policy: %w", err)
	}
	var p Policy
	if err := decodeStrict(data, &p); err != nil {
		return nil, errors.New("invalid federation policy JSON")
	}
	if p.Repository != origin || !validIdentity(p.Repository) || !validIdentity(p.Environment) || !validIdentity(p.Policy) || !validIdentity(p.Target) {
		return nil, errors.New("federation policy does not identify this repository, environment, policy and target")
	}
	endpoint, err := url.Parse(p.Endpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.ForceQuery || endpoint.EscapedPath() != "/api/v1/verification/coordinate" {
		return nil, errors.New("federation endpoint must be an HTTPS verification coordinator URL")
	}
	tokenData, err := readOperatorFile(p.TokenFile, top)
	if err != nil {
		return nil, fmt.Errorf("read federation bearer token: %w", err)
	}
	token := strings.TrimSpace(string(tokenData))
	if token == "" || strings.ContainsFunc(token, func(r rune) bool { return r < 33 || r > 126 }) {
		return nil, errors.New("invalid federation bearer token")
	}
	keyData, err := readOperatorFile(p.SigningKeyFile, top)
	if err != nil {
		return nil, fmt.Errorf("read federation signing key: %w", err)
	}
	key, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(keyData)))
	if err != nil || len(key) != ed25519.PrivateKeySize || !bytes.Equal(key, ed25519.NewKeyFromSeed(key[:ed25519.SeedSize])) {
		return nil, errors.New("invalid federation Ed25519 private key")
	}
	private := ed25519.PrivateKey(key)
	trusted := make([]ed25519.PublicKey, 0, len(p.TrustedPublicKeys))
	selfTrusted := false
	for _, encoded := range p.TrustedPublicKeys {
		key, err := base64.StdEncoding.Strict().DecodeString(encoded)
		if err != nil || len(key) != ed25519.PublicKeySize {
			return nil, errors.New("invalid federation Ed25519 public key")
		}
		trusted = append(trusted, ed25519.PublicKey(key))
		selfTrusted = selfTrusted || bytes.Equal(private.Public().(ed25519.PublicKey), key)
	}
	if !selfTrusted {
		return nil, errors.New("federation signing key is absent from trusted public keys")
	}
	return &Client{
		Repository:  p.Repository,
		Environment: p.Environment,
		Policy:      p.Policy,
		Target:      p.Target,
		endpoint:    endpoint.String(),
		token:       token,
		private:     private,
		trusted:     trusted,
		http: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func validIdentity(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, func(r rune) bool { return r < 32 || r == 127 })
}

// Use only the selected checkout and its local config, independent of inherited
// Git directory/config overrides (including replacement checkout locations).
func checkoutIdentity(root string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var env []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			env = append(env, entry)
		}
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir, cmd.Env = root, env
		out, err := cmd.Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r"), nil
	}
	top, err := run("rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", fmt.Errorf("resolve federation checkout: %w", err)
	}
	top, err = filepath.EvalSymlinks(top)
	if err != nil || !filepath.IsAbs(top) {
		return "", "", errors.New("invalid federation checkout root")
	}
	origin, err := run("config", "--local", "--no-includes", "--get-all", "remote.origin.url")
	if err != nil || !validIdentity(origin) {
		return "", "", errors.New("federation checkout requires exactly one origin URL")
	}
	return top, origin, nil
}

func readOperatorFile(path, root string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("federation input path must be absolute")
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, canonical)
	if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
		return nil, errors.New("federation inputs must be outside the checkout")
	}
	file, err := openOperatorFile(canonical)
	if err != nil {
		return nil, err
	}
	const maxSize = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, err
	}
	if len(data) > maxSize {
		return nil, errors.New("federation input exceeds size limit")
	}
	return data, nil
}

func decodeStrict(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after JSON document")
	}
	return nil
}
