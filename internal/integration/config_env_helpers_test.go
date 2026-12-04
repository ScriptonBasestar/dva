//go:build integration

package integration

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Scaffolding for TestConfigEnvRealSOPS.
//
// Everything here exists to answer one question the unit suite cannot: is the
// argv DVA builds the argv sops accepts, and does DVA's own exit contract hold
// when the real binary exits with a code of its own. So nothing in this file
// fakes a child process — it resolves the real binaries, builds the real dva,
// and runs them.

func repoRoot() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

var (
	dvaBinaryOnce sync.Once
	dvaBinaryPath string
	dvaBinaryErr  error
)

// dvaBinary builds cmd/dva once per test run.
//
// It compiles directly rather than through `make build`, which also regenerates
// checked-in files: a test must not rewrite the working tree it is being run
// against, and `make check-generate` would then be reporting on the test's edits
// instead of the author's.
func dvaBinary(t *testing.T) string {
	t.Helper()
	dvaBinaryOnce.Do(func() {
		dir, err := os.MkdirTemp("", "dva-bin-")
		if err != nil {
			dvaBinaryErr = err
			return
		}
		dvaBinaryPath = filepath.Join(dir, "dva")
		// Test the source's actual version. Feature fixtures declare their minimum
		// supported reader, rather than replacing the binary with an older stamp.
		cmd := exec.Command("go", "build",
			"-o", dvaBinaryPath, "./cmd/dva")
		cmd.Dir = repoRoot()
		if out, err := cmd.CombinedOutput(); err != nil {
			dvaBinaryErr = err
			t.Logf("go build: %s", out)
		}
	})
	if dvaBinaryErr != nil {
		t.Fatalf("building cmd/dva: %v", dvaBinaryErr)
	}
	return dvaBinaryPath
}

// realTool resolves name to an executable that works regardless of the working
// directory it is later run from.
//
// The indirection is not incidental. Version managers put shims on PATH that
// resolve the real binary from the *current* directory's configuration, and DVA
// runs sops with its own working directory — the config directory under test —
// where no such configuration exists. A shim would fail there for a reason that
// has nothing to do with what is being asserted, so the real path is resolved
// once, from the repository, and handed to the child directly.
func realTool(t *testing.T, name string) string {
	t.Helper()
	if dir, explicit := os.LookupEnv("DVA_INTEGRATION_TOOL_DIR"); explicit && (name == "sops" || name == "age" || name == "age-keygen") {
		p, err := explicitIntegrationTool(dir, name)
		if err != nil {
			t.Fatalf("DVA_INTEGRATION_TOOL_DIR: %v", err)
		}
		return p
	}
	if mise, err := exec.LookPath("mise"); err == nil {
		cmd := exec.Command(mise, "which", name)
		cmd.Dir = repoRoot()
		if out, err := cmd.Output(); err == nil {
			if p := strings.TrimSpace(string(out)); p != "" {
				return p
			}
		}
	}
	p, err := lookPathOutsideShims(name, os.Getenv("PATH"))
	if err != nil {
		t.Skipf("%s is not installed outside a version-manager shim directory; see .mise.toml "+
			"and the config-env-platform CI job for where each tool comes from", name)
	}
	return p
}

func explicitIntegrationTool(dir, name string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("tool directory must be absolute")
	}
	if name != "sops" && name != "age" && name != "age-keygen" {
		return "", fmt.Errorf("unsupported explicit tool %q", name)
	}
	p := filepath.Join(dir, name)
	info, err := os.Lstat(p)
	if err != nil {
		return "", fmt.Errorf("explicit %s: %w", name, err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", fmt.Errorf("explicit %s must be a regular executable", name)
	}
	return p, nil
}

// lookPathOutsideShims is exec.LookPath over pathList minus version-manager shim
// directories. When mise has no configuration for name — sops is
// workstation-provided, not pinned in .mise.toml — `mise which` fails and PATH
// would otherwise hand back a shim, the cwd-dependent indirection realTool exists
// to avoid. Any directory named `shims` is skipped, not only mise's: asdf, rbenv
// and pyenv shims resolve from the working directory the same way.
//
// Relative entries are skipped too. The result is later run, or symlinked by
// toolPATH, from a different directory, where a relative path would name
// something else; and a relative PATH entry is not a location a workstation
// installs tools into.
func lookPathOutsideShims(name, pathList string) (string, error) {
	for _, dir := range filepath.SplitList(pathList) {
		if !filepath.IsAbs(dir) || filepath.Base(dir) == "shims" {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}

// minSopsVersion is the oldest sops whose argv and exit codes DVA's env bridge
// is proven against. It is a floor, not a pin: workstations use whatever sops
// devenv installed, and the config-env-platform CI job runs this version and
// the latest stable release so both ends of the supported range stay covered.
var minSopsVersion = [3]int{3, 13, 1}

// sopsVersionRE accepts what the config-env-platform job's toolchain check
// accepts: `sops X.Y.Z`, alone or followed by a space. A suffix glued to the
// patch number — a prerelease such as 3.13.1-rc1 — is not a release the floor
// speaks for, so it does not match.
var sopsVersionRE = regexp.MustCompile(`^sops (\d+)\.(\d+)\.(\d+)(?: |$)`)

// parseSopsVersion reads the version from the first line of `sops --version`
// output only. Official builds print their own version there; a later line, or
// a wrapper's line printed after it, is not the binary's version.
func parseSopsVersion(out string) ([3]int, error) {
	var got [3]int
	first, _, _ := strings.Cut(out, "\n")
	first = strings.TrimSuffix(first, "\r")
	m := sopsVersionRE.FindStringSubmatch(first)
	if m == nil {
		return got, fmt.Errorf("first line %q is not `sops X.Y.Z` (a prerelease or wrapper is not accepted)", first)
	}
	for i := range got {
		got[i], _ = strconv.Atoi(m[i+1])
	}
	return got, nil
}

// realSops is realTool for sops plus the floor. It logs which binary and version
// a run exercised, so a pass is attributable, and fails rather than skips below
// the floor: an older sops is a misconfigured environment, not a missing one.
func realSops(t *testing.T) string {
	t.Helper()
	p := realTool(t, "sops")
	out, err := exec.Command(p, "--version", "--disable-version-check").CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v: %s", p, err, out)
	}
	got, err := parseSopsVersion(string(out))
	if err != nil {
		t.Fatalf("%s --version: %v", p, err)
	}
	t.Logf("sops %d.%d.%d at %s", got[0], got[1], got[2], p)
	for i := range got {
		if got[i] != minSopsVersion[i] {
			if got[i] < minSopsVersion[i] {
				t.Fatalf("sops %d.%d.%d at %s is below the supported floor %d.%d.%d",
					got[0], got[1], got[2], p, minSopsVersion[0], minSopsVersion[1], minSopsVersion[2])
			}
			break
		}
	}
	return p
}

// toolPATH returns a PATH whose first entry contains only the resolved tools, so
// that DVA's own exec.LookPath finds a real binary from any working directory.
// The inherited PATH is kept after it: git and the rest still have to resolve.
func toolPATH(t *testing.T, tools map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, target := range tools {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// sopsFixture is a config directory holding a real age identity, a real
// sops-encrypted source, and a git repository that ignores the target — the
// state a correctly configured project is actually in.
type sopsFixture struct {
	t       *testing.T
	dir     string
	keyFile string
	path    string
	env     []string
}

const (
	realSopsSentinel = "s3ntinel-9f2c4a-plaintext-must-never-surface"
	// Deliberately awkward: an unquoted value truncating at " #" and a quoted one
	// keeping it is exactly where a dotenv round trip can silently differ, so the
	// fixture carries both.
	realSopsPlaintext = "DVA_BRIDGE_SENTINEL=" + realSopsSentinel + "\n" +
		"QUOTED=\"has spaces\"\n" +
		"HASHY=\"tok-123 # not a comment\"\n"
)

// newSopsFixture encrypts plaintext with a throwaway identity generated for this
// test only. No key material is committed: an identity that lives for the length
// of one t.TempDir cannot leak into the repository.
func newSopsFixture(t *testing.T, plaintext string) *sopsFixture {
	t.Helper()
	sops, keygen, git := realSops(t), realTool(t, "age-keygen"), realTool(t, "git")

	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	keyFile := filepath.Join(dir, "age-identity.txt")

	out, err := exec.Command(keygen, "-o", keyFile).CombinedOutput()
	if err != nil {
		t.Fatalf("age-keygen: %v: %s", err, out)
	}
	pub := agePublicKey(t, string(out))

	plainFile := filepath.Join(dir, "plain.env")
	if err := os.WriteFile(plainFile, []byte(plaintext), 0o600); err != nil {
		t.Fatal(err)
	}
	enc, err := exec.Command(sops, "encrypt", "--input-type", "dotenv",
		"--output-type", "dotenv", "--age", pub, plainFile).Output()
	if err != nil {
		t.Fatalf("sops encrypt: %v", err)
	}
	if err := os.Remove(plainFile); err != nil {
		t.Fatal(err)
	}

	writeAll(t, dir, map[string]string{
		"secrets.env.enc": string(enc),
		"dva.yml": "version: \"0.1.45\"\nenv_file:\n" +
			"  - {path: .env, sops_source: secrets.env.enc}\n",
		".gitignore": ".env\nage-identity.txt\n",
	})
	initRepo(t, git, dir, "dva.yml", ".gitignore", "secrets.env.enc")

	return &sopsFixture{
		t: t, dir: dir, keyFile: keyFile,
		path: toolPATH(t, map[string]string{"sops": sops, "git": git}),
	}
}

// newSopsFixtureWithEnvBridge is newSopsFixture's counterpart for seal/show:
// the same real age identity, real sops-encrypted source and git repository,
// but dva.yml also declares env_bridge and a matching .sops.yaml creation
// rule. version is the config's own declared version: string, taken as a
// parameter rather than baked in — TestConfigEnvGatedCommandsRealBinary needs
// one that leaves EnvBridgeVersionSatisfied false without also tripping
// checkConfigVersion against the running dva's own compiled-in version.
func newSopsFixtureWithEnvBridge(t *testing.T, plaintext, version string, allowSeal, allowShow bool) *sopsFixture {
	t.Helper()
	sops, keygen, git := realSops(t), realTool(t, "age-keygen"), realTool(t, "git")

	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	keyFile := filepath.Join(dir, "age-identity.txt")

	out, err := exec.Command(keygen, "-o", keyFile).CombinedOutput()
	if err != nil {
		t.Fatalf("age-keygen: %v: %s", err, out)
	}
	pub := agePublicKey(t, string(out))

	plainFile := filepath.Join(dir, "plain.env")
	if err := os.WriteFile(plainFile, []byte(plaintext), 0o600); err != nil {
		t.Fatal(err)
	}
	enc, err := exec.Command(sops, "encrypt", "--input-type", "dotenv",
		"--output-type", "dotenv", "--age", pub, plainFile).Output()
	if err != nil {
		t.Fatalf("sops encrypt: %v", err)
	}
	if err := os.Remove(plainFile); err != nil {
		t.Fatal(err)
	}

	writeAll(t, dir, map[string]string{
		"secrets.env.enc": string(enc),
		"dva.yml": fmt.Sprintf("version: %q\nenv_bridge:\n  allow_seal: %t\n  allow_show: %t\n"+
			"env_file:\n  - {path: .env, sops_source: secrets.env.enc}\n", version, allowSeal, allowShow),
		".sops.yaml": fmt.Sprintf("creation_rules:\n  - path_regex: \\.enc$\n    age: %s\n", pub),
		".gitignore": ".env\nage-identity.txt\n",
	})
	initRepo(t, git, dir, "dva.yml", ".gitignore", "secrets.env.enc")

	return &sopsFixture{
		t: t, dir: dir, keyFile: keyFile,
		path: toolPATH(t, map[string]string{"sops": sops, "git": git}),
	}
}

// newSealFixture is newSopsFixtureWithEnvBridge's counterpart for seal itself:
// seal is create-only (codeSourceExists, no --force — see config_env_seal.go),
// so its fixture must start with a plaintext target ready to encrypt and no
// source yet, the reverse of every other sopsFixture constructor here, which
// all start from an already-encrypted source. version is a parameter for the
// same reason newSopsFixtureWithEnvBridge takes one: the caller picks a value
// that satisfies EnvBridgeVersionSatisfied without also tripping
// checkConfigVersion against the running dva's own compiled-in version.
func newSealFixture(t *testing.T, plaintext, version string, allowSeal, allowShow bool) *sopsFixture {
	t.Helper()
	sops, keygen, git := realSops(t), realTool(t, "age-keygen"), realTool(t, "git")

	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	keyFile := filepath.Join(dir, "age-identity.txt")

	out, err := exec.Command(keygen, "-o", keyFile).CombinedOutput()
	if err != nil {
		t.Fatalf("age-keygen: %v: %s", err, out)
	}
	pub := agePublicKey(t, string(out))

	writeAll(t, dir, map[string]string{
		".env": plaintext,
		"dva.yml": fmt.Sprintf("version: %q\nenv_bridge:\n  allow_seal: %t\n  allow_show: %t\n"+
			"env_file:\n  - {path: .env, sops_source: secrets.env.enc}\n", version, allowSeal, allowShow),
		".sops.yaml": fmt.Sprintf("creation_rules:\n  - path_regex: \\.enc$\n    age: %s\n", pub),
		".gitignore": ".env\nage-identity.txt\n",
	})
	initRepo(t, git, dir, "dva.yml", ".gitignore", ".sops.yaml")

	return &sopsFixture{
		t: t, dir: dir, keyFile: keyFile,
		path: toolPATH(t, map[string]string{"sops": sops, "git": git}),
	}
}

// agePublicKey pulls the recipient out of age-keygen's report. The private half
// is never read by this process; only sops ever opens the identity file.
func agePublicKey(t *testing.T, out string) string {
	t.Helper()
	for line := range strings.SplitSeq(out, "\n") {
		if _, rest, ok := strings.Cut(line, "Public key: "); ok {
			return strings.TrimSpace(rest)
		}
	}
	t.Fatalf("age-keygen reported no public key: %s", out)
	return ""
}

func writeAll(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// initRepo makes the fixture a real repository so the git guard is decided by
// git itself. The identity is set locally because a runner with no global
// git config would otherwise fail at commit time. tracked names the files to
// commit — callers whose source does not exist yet (seal's fixture) pass a
// set that omits it, since `git add` on a missing path is itself a fatal
// error, not a no-op.
func initRepo(t *testing.T, git, dir string, tracked ...string) {
	t.Helper()
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"config", "user.email", "dva-test@example.invalid"},
		{"config", "user.name", "dva test"},
		append([]string{"add"}, tracked...),
		{"commit", "--quiet", "-m", "fixture"},
	} {
		cmd := exec.Command(git, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

// run executes dva in the fixture directory and returns its exit code with the
// two streams kept apart, because which stream a message lands on is part of
// what the contract fixes.
func (f *sopsFixture) run(keyFile string, args ...string) (code int, stdout, stderr string) {
	f.t.Helper()
	cmd := exec.Command(dvaBinary(f.t), args...)
	isolateSOPSFixtureTerminal(cmd)
	cmd.Dir = f.dir
	cmd.Env = append(os.Environ(),
		"PATH="+f.path,
		"SOPS_AGE_KEY_FILE="+keyFile,
		"EDITOR=true",
	)
	var outBuf, errBuf strings.Builder
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			f.t.Fatalf("running dva: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return code, outBuf.String(), errBuf.String()
}

func (f *sopsFixture) file(rel string) string { return filepath.Join(f.dir, rel) }

// noResidue asserts the invariant that outlives every individual outcome: a
// temporary file is either committed or removed, never left.
func (f *sopsFixture) noResidue() {
	f.t.Helper()
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range entries {
		// TASK-284 moved the marker from the front of the name to the middle:
		// a temp now carries its target's name first, so that a stray one falls
		// under the same ignore rule the target does.
		if strings.Contains(e.Name(), ".dva-env-") && strings.HasSuffix(e.Name(), ".tmp") {
			f.t.Errorf("temporary artifact left behind: %s", e.Name())
		}
	}
}
