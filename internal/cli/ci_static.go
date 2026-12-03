package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/ScriptonBasestar/dva/internal/statedir"
)

type staticRegistration struct {
	Schema     string `json:"schema"`
	Executable string `json:"executable"`
	SHA256     string `json:"sha256"`
}

type staticProviderResult struct {
	Schema         string   `json:"schema"`
	Disposition    string   `json:"disposition"`
	Base           string   `json:"base"`
	Head           string   `json:"head"`
	SnapshotDigest string   `json:"snapshot_digest"`
	Checks         []string `json:"checks"`
	SkippedChecks  []string `json:"skipped_checks"`
	FullRequired   *bool    `json:"full_required"`
	Reason         string   `json:"reason,omitempty"`
}

var staticCheckName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

type staticReceipt struct {
	Schema         string                `json:"schema"`
	StartedAt      time.Time             `json:"started_at"`
	FinishedAt     time.Time             `json:"finished_at"`
	ProviderSHA256 string                `json:"provider_sha256,omitempty"`
	Result         *staticProviderResult `json:"result,omitempty"`
	Error          string                `json:"error,omitempty"`
}

func readStaticRegistration() (staticRegistration, error) {
	var r staticRegistration
	u, err := user.Current()
	if err != nil || u.HomeDir == "" || !filepath.IsAbs(u.HomeDir) {
		return r, errors.New("cannot determine static provider host home")
	}
	dir := filepath.Join(u.HomeDir, ".config", "dva")
	for _, path := range []string{u.HomeDir, filepath.Dir(dir), dir} {
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || !staticFileOwned(info) {
			return r, fmt.Errorf("untrusted static provider configuration directory %s", path)
		}
	}
	path := filepath.Join(dir, "static-provider.json")
	info, err := os.Lstat(path)
	if err != nil {
		return r, fmt.Errorf("static provider unavailable: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > 8192 || !staticFileOwned(info) {
		return r, errors.New("static provider registration must be a non-writable regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return r, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return r, errors.New("static provider registration changed during open")
	}
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(data) > 8192 {
		return r, errors.New("cannot read static provider registration")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&r); err != nil {
		return r, err
	}
	if d.Decode(new(any)) != io.EOF || r.Schema != "dva-static-provider-registration/1" || !filepath.IsAbs(r.Executable) || !validSHA256(r.SHA256) {
		return r, errors.New("invalid static provider registration")
	}
	installDir := filepath.Join(u.HomeDir, ".local", "share", "ce", "bin")
	if filepath.Dir(filepath.Clean(r.Executable)) != installDir {
		return r, errors.New("static provider must be installed in the host CLI directory")
	}
	for _, path := range []string{filepath.Join(u.HomeDir, ".local"), filepath.Join(u.HomeDir, ".local", "share"), filepath.Dir(installDir), installDir} {
		info, statErr := os.Lstat(path)
		if statErr != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 || !staticFileOwned(info) {
			return r, fmt.Errorf("untrusted static provider installation directory %s", path)
		}
	}
	return r, nil
}

func validSHA256(value string) bool {
	if len(value) != 64 || value != strings.ToLower(value) {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func staticGitCommit(ctx context.Context, root, ref string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/git", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	cmd.Dir = root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0"}
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve commit: %w", err)
	}
	value := strings.TrimSpace(string(data))
	if len(value) != 40 && len(value) != 64 {
		return "", errors.New("git returned an invalid commit identity")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", errors.New("git returned an invalid commit identity")
	}
	return value, nil
}

func copyStaticProvider(r staticRegistration, dir string) (string, error) {
	before, err := os.Lstat(r.Executable)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0022 != 0 || !staticFileOwned(before) {
		return "", errors.New("untrusted static provider executable")
	}
	f, err := os.Open(r.Executable)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() || info.Size() > 100<<20 {
		return "", errors.New("invalid static provider executable")
	}
	path := filepath.Join(dir, "provider")
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0500)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hash), io.LimitReader(f, 100<<20+1))
	closeErr := out.Close()
	if err = errors.Join(copyErr, closeErr); err != nil {
		return "", err
	}
	if n > 100<<20 {
		return "", errors.New("static provider executable exceeds size limit")
	}
	if hex.EncodeToString(hash.Sum(nil)) != r.SHA256 {
		return "", errors.New("static provider fingerprint mismatch")
	}
	return path, nil
}

func runCIStatic(parent context.Context, plan bool) (retErr error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return errors.New("static provider supervision unsupported on this platform")
	}
	started := time.Now().UTC()
	ctx, cancel := context.WithTimeout(parent, 115*time.Second)
	defer cancel()
	external, err := deadline.Start(started)
	if err != nil {
		return err
	}
	ctx, cancelExternal := external.Bound(ctx)
	defer cancelExternal()
	receipt := staticReceipt{Schema: "dva-static-receipt/1", StartedAt: started}
	if !plan {
		defer func() {
			receipt.FinishedAt = time.Now().UTC()
			if retErr != nil {
				receipt.Error = retErr.Error()
			}
			retErr = errors.Join(retErr, writeStaticReceipt(receipt))
			if retErr == nil && receipt.Result != nil {
				retErr = output.PrintJSON(receipt.Result)
			}
		}()
	}
	r, err := readStaticRegistration()
	if err != nil {
		return err
	}
	receipt.ProviderSHA256 = r.SHA256
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	baseRef := os.Getenv("DVA_BASE")
	if baseRef == "" {
		return errors.New("DVA_BASE is required for static-only CI")
	}
	base, err := staticGitCommit(ctx, root, baseRef)
	if err != nil {
		return err
	}
	head, err := staticGitCommit(ctx, root, "HEAD")
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("/tmp", "dva-static-provider-")
	if err != nil {
		return err
	}
	defer func() {
		removeErr := os.Remove(filepath.Join(dir, "provider"))
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		retErr = errors.Join(retErr, removeErr, os.Remove(dir))
	}()
	provider, err := copyStaticProvider(r, dir)
	if err != nil {
		return err
	}
	op := "execute"
	if plan {
		op = "plan"
	}
	child := exec.CommandContext(ctx, provider, op, "--checkout", root, "--base", base, "--head", head, "--json")
	child.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "XDG_CONFIG_HOME=/nonexistent", "XDG_CACHE_HOME=/nonexistent", "XDG_STATE_HOME=/nonexistent"}
	resourceConfigureProcess(child)
	child.Cancel = func() error { return resourceKillGroup(child.Process.Pid) }
	child.WaitDelay = 2 * time.Second
	var stdout, stderr staticLimitedBuffer
	child.Stdout, child.Stderr = &stdout, &stderr
	err = child.Run()
	if child.Process != nil && !resourceGroupGone(child.Process.Pid) {
		err = errors.Join(err, resourceKillGroup(child.Process.Pid), errors.New("static provider left a process group"))
	}
	var result staticProviderResult
	decoder := json.NewDecoder(&stdout.Buffer)
	decoder.DisallowUnknownFields()
	if decodeErr := decoder.Decode(&result); decodeErr != nil || decoder.Decode(new(any)) != io.EOF {
		return errors.Join(err, errors.New("invalid static provider result"))
	}
	if err := validateStaticResult(result, base, head); err != nil {
		return err
	}
	result.Reason = ""
	receipt.Result = &result
	if err != nil || (plan && result.Disposition != "planned") || (!plan && result.Disposition != "passed") {
		return errors.Join(err, fmt.Errorf("static provider disposition: %s", result.Disposition))
	}
	if plan {
		return output.PrintJSON(result)
	}
	return nil
}

func validateStaticResult(result staticProviderResult, base, head string) error {
	if result.Schema != "dva-static-provider/1" || result.Base != base || result.Head != head || !validSHA256(result.SnapshotDigest) || result.FullRequired == nil || result.Checks == nil || result.SkippedChecks == nil || (result.Disposition != "planned" && result.Disposition != "passed" && result.Disposition != "refused" && result.Disposition != "failed") || (result.Disposition == "passed" && len(result.Checks) == 0) {
		return errors.New("static provider result does not match the request")
	}
	for _, check := range append(result.Checks, result.SkippedChecks...) {
		if !staticCheckName.MatchString(check) {
			return errors.New("static provider returned an invalid check name")
		}
	}
	return nil
}

type staticLimitedBuffer struct{ bytes.Buffer }

func (b *staticLimitedBuffer) Write(data []byte) (int, error) {
	if b.Len()+len(data) > 1<<20 {
		return 0, errors.New("static provider output exceeds limit")
	}
	return b.Buffer.Write(data)
}

func writeStaticReceipt(receipt staticReceipt) error {
	root, err := statedir.HostRoot()
	if err != nil {
		return err
	}
	dir := filepath.Join(root, "ci-static")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || !staticFileOwned(info) {
		return errors.New("untrusted static receipt directory")
	}
	f, err := os.CreateTemp(dir, "receipt-*.json")
	if err != nil {
		return err
	}
	return errors.Join(json.NewEncoder(f).Encode(receipt), f.Close())
}
