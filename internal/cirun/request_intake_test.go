//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

const intakeConfig = `ci:
  profiles:
    full:
      timeout: 1m
      admission:
        class: heavy
        priority: normal
        wait_timeout: 10s
      steps:
        - name: unit
          run: "true"
    plain:
      timeout: 1m
      steps:
        - name: unit
          run: "true"
`

// intakeFixture is a committed Git worktree with an admission profile, a
// private request store, and none of the variables that refuse a request.
type intakeFixture struct {
	root  string
	store RequestStore
}

func newIntakeFixture(t *testing.T, files map[string]string) intakeFixture {
	t.Helper()
	// TestMain clears these once: t.Setenv here would forbid t.Parallel.
	for _, name := range append(slices.Clone(requestDisqualifyingEnv), "DVA_RESOURCE_POLICY", "DVA_CI_SUPERVISOR") {
		if os.Getenv(name) != "" {
			t.Fatalf("%s is set before the intake fixture", name)
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if files == nil {
		files = map[string]string{}
	}
	// %q prints a map in key order, so equal files give an equal key.
	copyRepoTemplate(t, root, fmt.Sprintf("intake %q", files), func() { buildIntakeRepo(t, root, files) })
	return intakeFixture{root: root, store: RequestStore{Dir: filepath.Join(t.TempDir(), "requests")}}
}

func buildIntakeRepo(t *testing.T, root string, files map[string]string) {
	t.Helper()
	if err := runGit(root, "init", "-q", "--template="); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	// A host-wide ignore for .ce/ must not silently drop the declaration
	// from the fixture commit. Keep project-local .gitignore rules active.
	if err := runGit(root, "config", "--local", "core.excludesFile", os.DevNull); err != nil {
		t.Fatalf("isolate fixture excludes: %v", err)
	}
	if _, ok := files[config.FileName]; !ok {
		files[config.FileName] = intakeConfig
	}
	if _, ok := files["src/input"]; !ok {
		files["src/input"] = "one\n"
	}
	for name, data := range files {
		writeTreeFile(t, filepath.Join(root, name), data)
	}
	commitIntakeFixture(t, root, "init")
}

func writeIntakeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeTreeFile writes a committed fixture file with the mode git checkout
// gives it (0666 under the umask): the input fingerprint hashes the mode, so
// a requester tree and a drain work tree of the same commit must agree.
func writeTreeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o666); err != nil {
		t.Fatal(err)
	}
}

func commitIntakeFixture(t *testing.T, root, msg string) {
	t.Helper()
	for _, args := range [][]string{{"add", "-A"}, {"-c", "maintenance.auto=false", "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", msg}} {
		if err := runGit(root, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
}

func headOf(t *testing.T, root string) string {
	t.Helper()
	out, err := requestGitOutput(context.Background(), root, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func (f intakeFixture) submit(t *testing.T, in IntakeRequest) IntakeResult {
	t.Helper()
	if in.Dir == "" {
		in.Dir = f.root
	}
	if in.Profile == "" {
		in.Profile = "full"
	}
	res, err := SubmitQueueRequest(context.Background(), f.store, in)
	if err != nil {
		t.Fatalf("SubmitQueueRequest(%+v) internal error: %v", in, err)
	}
	return res
}

// wantRefusal expects a rejected request: exit 2 and no record.
func wantRefusal(t *testing.T, res IntakeResult, reason string) {
	t.Helper()
	if res.Reason != reason || res.State != RequestRejected || res.ExitCode != 2 || res.Record != nil {
		t.Fatalf("result = %+v, want rejected %s exit 2 without a record", res, reason)
	}
}

func TestQueueComparisonBaseBindsIntakeAndDrain(t *testing.T) {
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_base_required: true\n", 1)
	f := newIntakeFixture(t, map[string]string{config.FileName: spec})
	firstBase := headOf(t, f.root)
	writeTreeFile(t, filepath.Join(f.root, "src/input"), "two\n")
	commitIntakeFixture(t, f.root, "more input")
	head := headOf(t, f.root)
	wantRefusal(t, f.submit(t, IntakeRequest{Head: head}), ReasonInvalidRequest)
	wantRefusal(t, f.submit(t, IntakeRequest{Head: head, Base: "HEAD"}), ReasonInvalidRequest)

	first := f.submit(t, IntakeRequest{Head: head, Base: firstBase})
	second := f.submit(t, IntakeRequest{Head: head, Base: head})
	repeat := f.submit(t, IntakeRequest{Head: head, Base: firstBase})
	if first.Record == nil || second.Record == nil || repeat.Record == nil {
		t.Fatalf("queue results: %+v %+v %+v", first, second, repeat)
	}
	if first.Record.Version != 2 || first.Record.Base != firstBase ||
		first.Record.Key == second.Record.Key || first.Record.ID != repeat.Record.ID {
		t.Fatalf("base did not bind queue identity: %+v %+v %+v", first.Record, second.Record, repeat.Record)
	}

	t.Setenv("DVA_BASE", head)
	tree := drainTree(t, *first.Record)
	dc, _, skip := readDrainConfig(context.Background(), *first.Record, tree, drainTestPolicy())
	if skip != nil {
		t.Fatalf("read base-bound drain configuration: %v", skip)
	}
	if got, ok := lookupCIEnvironment(dc.opts.Env, "DVA_BASE"); !ok || got != firstBase {
		t.Fatalf("drain DVA_BASE = %q, want recorded base %q", got, firstBase)
	}
	changed := *first.Record
	changed.Base = head
	_, _, skip = readDrainConfig(context.Background(), changed, tree, drainTestPolicy())
	wantDrainSkip(t, skip, ReasonInvalidRequest)
}

// The estimate carries admission.cores as declared, and nothing when the
// profile keeps the class default (dva TASK-638).
func TestSubmitQueueRequestEstimateCores(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	if res := f.submit(t, IntakeRequest{CheckDirty: true}); res.Record == nil || res.Record.Estimate.Cores != 0 {
		t.Fatalf("estimate without cores = %+v", res)
	}
	declared := newIntakeFixture(t, map[string]string{config.FileName: strings.Replace(intakeConfig, "wait_timeout: 10s", "wait_timeout: 10s\n        cores: 3", 1)})
	if res := declared.submit(t, IntakeRequest{CheckDirty: true}); res.Record == nil || res.Record.Estimate.Cores != 3 {
		t.Fatalf("estimate with cores 3 = %+v", res)
	}
}

func TestSubmitQueueRequestRecordsDedupsAndReruns(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	first := f.submit(t, IntakeRequest{CheckDirty: true})
	if first.Intake != IntakeRecorded || first.State != RequestPending || first.ExitCode != 0 || first.Record == nil {
		t.Fatalf("first submit = %+v", first)
	}
	rec := first.Record
	if rec.Head != headOf(t, f.root) || rec.Root != f.root || rec.Top != f.root || rec.RelPath != "." || rec.ConfigPath != config.FileName ||
		rec.Profile != "full" || rec.Estimate.Class != "heavy" || rec.Estimate.WaitTimeout != "10s" || rec.UID != os.Getuid() {
		t.Fatalf("record = %+v", rec)
	}

	live := f.submit(t, IntakeRequest{CheckDirty: true})
	if live.Intake != IntakeLive || live.Record.ID != rec.ID || live.ExitCode != 0 {
		t.Fatalf("second submit = %+v, want the live request %s", live, rec.ID)
	}

	finishRequest(t, f.store, rec.ID, RequestFail)
	finished := f.submit(t, IntakeRequest{CheckDirty: true})
	if finished.Intake != IntakeFinished || finished.State != RequestFail || finished.ExitCode != 1 || finished.Record.Receipt == "" {
		t.Fatalf("submit after a fail = %+v", finished)
	}
	rerun := f.submit(t, IntakeRequest{CheckDirty: true, Rerun: true})
	if rerun.Intake != IntakeRecorded || rerun.Record.ID == rec.ID || rerun.ExitCode != 0 {
		t.Fatalf("rerun = %+v", rerun)
	}
	finishRequest(t, f.store, rerun.Record.ID, RequestFail)
	limited := f.submit(t, IntakeRequest{CheckDirty: true, Rerun: true})
	if limited.Intake != IntakeFinished || limited.Reason != ReasonRerunLimit || limited.Record.ID != rerun.Record.ID || limited.ExitCode != 1 {
		t.Fatalf("third request = %+v, want rerun_limit with the last result", limited)
	}
}

func TestSubmitQueueRequestRefusesNestedOrRedirectedRuns(t *testing.T) {
	f := newIntakeFixture(t, nil)
	for _, name := range requestDisqualifyingEnv {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "set")
			wantRefusal(t, f.submit(t, IntakeRequest{CheckDirty: true}), ReasonInvalidRequest)
		})
	}
	if all, err := f.store.List(true); err != nil || len(all) != 0 {
		t.Fatalf("refused requests were recorded: %v, %v", all, err)
	}
}

func TestSubmitQueueRequestRootIsTheDiscoveredConfigDir(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	res := f.submit(t, IntakeRequest{Dir: filepath.Join(f.root, "src"), CheckDirty: true})
	if res.Intake != IntakeRecorded || res.Record.Root != f.root || res.Record.RelPath != "." {
		t.Fatalf("submit from src = %+v", res)
	}
	// The same request from the root is the same key.
	if again := f.submit(t, IntakeRequest{CheckDirty: true}); again.Intake != IntakeLive || again.Record.ID != res.Record.ID {
		t.Fatalf("submit from root = %+v, want %s", again, res.Record.ID)
	}
}

func TestSubmitQueueRequestRootOutsideHeadIsIgnoredInput(t *testing.T) {
	f := newIntakeFixture(t, nil)
	writeIntakeFile(t, filepath.Join(f.root, "new", config.FileName), intakeConfig)
	res := f.submit(t, IntakeRequest{Dir: filepath.Join(f.root, "new")})
	if res.Reason != ReasonIgnoredInput || res.State != RequestSkipped || res.ExitCode != 1 || !slices.Equal(res.Paths, []string{"new"}) {
		t.Fatalf("submit from an untracked root = %+v", res)
	}
}

func TestSubmitQueueRequestDirtyWorktreeAndHead(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	head := headOf(t, f.root)
	writeIntakeFile(t, filepath.Join(f.root, "src", "input"), "changed\n")
	wantRefusal(t, f.submit(t, IntakeRequest{CheckDirty: true}), ReasonDirtyWorktree)
	// --head names the commit, so the dirty check does not apply.
	res := f.submit(t, IntakeRequest{Head: strings.ToUpper(head)})
	if res.Intake != IntakeRecorded || res.Record.Head != head {
		t.Fatalf("submit with --head = %+v", res)
	}
	for _, bad := range []string{head[:12], strings.Repeat("0", 40), "HEAD", strings.Repeat("g", 40)} {
		wantRefusal(t, f.submit(t, IntakeRequest{Head: bad}), ReasonInvalidRequest)
	}
}

func TestSubmitQueueRequestConfigRules(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	wantRefusal(t, f.submit(t, IntakeRequest{Profile: "plain", CheckDirty: true}), ReasonAdmissionRequired)
	wantRefusal(t, f.submit(t, IntakeRequest{Profile: "missing", CheckDirty: true}), ReasonConfigError)
	wantRefusal(t, f.submit(t, IntakeRequest{Subproject: "nope", CheckDirty: true}), ReasonConfigError)

	// An override the commit does not have is an input the drain cannot see.
	override := filepath.Join(f.root, "dva"+config.OverrideExt)
	writeIntakeFile(t, override, "ci:\n  profiles:\n    full:\n      timeout: 2m\n")
	res := f.submit(t, IntakeRequest{CheckDirty: true})
	if res.Reason != ReasonIgnoredInput || res.State != RequestSkipped || res.ExitCode != 1 || !slices.Equal(res.Paths, []string{"dva" + config.OverrideExt}) {
		t.Fatalf("submit with an untracked override = %+v", res)
	}
	if err := os.Remove(override); err != nil {
		t.Fatal(err)
	}

	// A config that resolves outside the worktree is refused even when the
	// commit has the file.
	outside := filepath.Join(t.TempDir(), config.FileName)
	writeIntakeFile(t, outside, intakeConfig)
	configPath := filepath.Join(f.root, config.FileName)
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, configPath); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, f.submit(t, IntakeRequest{Head: headOf(t, f.root)}), ReasonConfigOutsideHead)
	if all, err := f.store.List(true); err != nil || len(all) != 0 {
		t.Fatalf("refused requests were recorded: %v, %v", all, err)
	}
}

func TestSubmitQueueRequestEnvFiles(t *testing.T) {
	t.Parallel()
	required := strings.Replace(intakeConfig, "ci:\n", "env_file:\n  - {path: .env.ci, required: true}\nci:\n", 1)
	f := newIntakeFixture(t, map[string]string{config.FileName: required})
	wantRefusal(t, f.submit(t, IntakeRequest{CheckDirty: true}), ReasonEnvIncomplete)

	// An ignored env file is measured in the worktree, not in the commit.
	optional := strings.Replace(intakeConfig, "ci:\n", "env_file:\n  - {path: .env}\nci:\n", 1)
	g := newIntakeFixture(t, map[string]string{config.FileName: optional, ".gitignore": ".env\n"})
	writeIntakeFile(t, filepath.Join(g.root, ".env"), "TOKEN=one\n")
	res := g.submit(t, IntakeRequest{CheckDirty: true})
	if res.Intake != IntakeRecorded || len(res.Record.EnvFiles) != 1 {
		t.Fatalf("submit with an ignored .env = %+v", res)
	}
	env := res.Record.EnvFiles[0]
	if !env.Present || env.Digest == "" || env.Location != ".env" || env.Path != filepath.Join(g.root, ".env") {
		t.Fatalf("env file = %+v", env)
	}
	// A changed env file is another key.
	writeIntakeFile(t, filepath.Join(g.root, ".env"), "TOKEN=two\n")
	changed := g.submit(t, IntakeRequest{CheckDirty: true})
	if changed.Intake != IntakeRecorded || changed.Record.ID == res.Record.ID || changed.Record.Key == res.Record.Key {
		t.Fatalf("submit after the env file changed = %+v", changed)
	}
}

func TestSubmitQueueRequestWorktreesShareTheKey(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	other := filepath.Join(t.TempDir(), "other")
	if err := runGit(f.root, "worktree", "add", "-q", "--detach", other, "HEAD"); err != nil {
		t.Fatalf("git worktree add: %v", err)
	}
	first := f.submit(t, IntakeRequest{CheckDirty: true})
	second := f.submit(t, IntakeRequest{Dir: other, CheckDirty: true})
	if first.Intake != IntakeRecorded || second.Intake != IntakeLive || second.Record.ID != first.Record.ID || second.Record.Key != first.Record.Key {
		t.Fatalf("worktree submits = %+v and %+v, want one request", first, second)
	}
}

func TestSubmitQueueRequestStoreErrorIsExit5(t *testing.T) {
	f := newIntakeFixture(t, nil)
	blocked := filepath.Join(t.TempDir(), "requests")
	writeIntakeFile(t, blocked, "not a directory\n")
	f.store = RequestStore{Dir: blocked}
	res := f.submit(t, IntakeRequest{CheckDirty: true})
	if res.Reason != ReasonStoreError || res.State != RequestError || res.ExitCode != 5 || res.Record != nil {
		t.Fatalf("submit to a broken store = %+v", res)
	}
}

// TestCheckCatFileNUL drives the -Z probe with fake git executables on PATH:
// it needs an option list line for -Z printed with exit 129 or 0 (Git 2.56.1
// prints -h help with 0), and nothing else passes.
func TestCheckCatFileNUL(t *testing.T) {
	const withZ = "usage: git cat-file <type> <object>\n\n    -e                    check if <object> exists\n    -Z                    input and output are NUL-delimited\n"
	const withoutZ = "usage: git cat-file <type> <object>\n\n    -e                    check if <object> exists\n    -z                    input is NUL-delimited\n"
	for name, tc := range map[string]struct {
		out     string
		code    int
		wantErr string // empty: accepted
	}{
		"supported":       {withZ, 129, ""},
		"no -Z":           {withoutZ, 129, "does not support -Z"},
		"lowercase -z":    {"    -z  NUL input\n", 129, "does not support -Z"},
		"-Z in prose":     {"usage: use -Z for NUL\n", 129, "does not support -Z"},
		"exit 0":          {withZ, 0, ""},
		"exit 0 no -Z":    {withoutZ, 0, "does not support -Z"},
		"other exit code": {withZ, 128, "did not print its option list: exit 128"},
		"exit 1":          {withZ, 1, "did not print its option list: exit 1"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := t.TempDir()
			script := "#!/bin/sh\ncat <<'EOF'\n" + tc.out + "EOF\nexit " + strconv.Itoa(tc.code) + "\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			// The fake git comes first; the rest of PATH still serves cat.
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			err := checkCatFileNUL(context.Background())
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("checkCatFileNUL = %v, want nil", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("checkCatFileNUL = %v, want an error containing %q", err, tc.wantErr)
			}
		})
	}
	t.Run("git missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if err := checkCatFileNUL(context.Background()); err == nil || !strings.Contains(err.Error(), "git cat-file -h") {
			t.Fatalf("checkCatFileNUL without git = %v, want a git cat-file -h error", err)
		}
	})
}

// TestSubmitQueueRequestCommittedSymlinkInput drives the head kind "symlink"
// end to end: a committed config input that is a link out of the worktree (or
// to an absolute path) is config_outside_head even when the worktree no longer
// has the file, so only the commit can show it.
func TestSubmitQueueRequestCommittedSymlinkInput(t *testing.T) {
	t.Parallel()
	for name, target := range map[string]string{
		"relative escape": "../outside" + config.OverrideExt,
		"absolute":        filepath.Join(os.TempDir(), "dva-absent"+config.OverrideExt),
	} {
		t.Run(name, func(t *testing.T) {
			f := newIntakeFixture(t, nil)
			override := filepath.Join(f.root, "dva"+config.OverrideExt)
			if err := os.Symlink(target, override); err != nil {
				t.Fatal(err)
			}
			commitIntakeFixture(t, f.root, "link the override")
			head := headOf(t, f.root)
			if err := os.Remove(override); err != nil {
				t.Fatal(err)
			}
			res := f.submit(t, IntakeRequest{Head: head})
			wantRefusal(t, res, ReasonConfigOutsideHead)
			if !strings.Contains(res.Detail, "is a link in "+head) {
				t.Fatalf("detail %q does not name the link in the commit", res.Detail)
			}
		})
	}
}

// TestSubmitQueueRequestModuleInputs drives module files through the intake:
// a committed module is an input like the config, and a module the commit
// does not have is ignored_input named by its worktree-relative path.
func TestSubmitQueueRequestModuleInputs(t *testing.T) {
	t.Parallel()
	const module = "ci:\n  profiles:\n    extra:\n      timeout: 1m\n      steps:\n        - name: unit\n          run: \"true\"\n"
	withModule := "modules: [extra]\n" + intakeConfig
	modulePath := filepath.Join(config.DotDirName, "extra.yml")

	committed := newIntakeFixture(t, map[string]string{config.FileName: withModule, modulePath: module})
	res := committed.submit(t, IntakeRequest{CheckDirty: true})
	if res.Intake != IntakeRecorded || res.Record == nil {
		t.Fatalf("submit with a committed module = %+v", res)
	}

	// The module is written after the commit: untracked, so the dirty check
	// passes, but the drain could not read it from the commit.
	untracked := newIntakeFixture(t, map[string]string{config.FileName: withModule, modulePath: module})
	if err := runGit(untracked.root, "rm", "-q", "--cached", filepath.ToSlash(modulePath)); err != nil {
		t.Fatalf("git rm --cached: %v", err)
	}
	// commitIntakeFixture adds everything first, which would track it again.
	if err := runGit(untracked.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "untrack the module"); err != nil {
		t.Fatalf("git commit: %v", err)
	}
	got := untracked.submit(t, IntakeRequest{CheckDirty: true})
	if got.Reason != ReasonIgnoredInput || got.State != RequestSkipped || got.ExitCode != 1 || !slices.Equal(got.Paths, []string{filepath.ToSlash(modulePath)}) {
		t.Fatalf("submit with an untracked module = %+v", got)
	}

	// A module that links out of the worktree is refused like the config
	// itself, before the commit is asked.
	linked := newIntakeFixture(t, map[string]string{config.FileName: withModule})
	outside := filepath.Join(t.TempDir(), "extra.yml")
	writeIntakeFile(t, outside, module)
	if err := os.MkdirAll(filepath.Join(linked.root, config.DotDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(linked.root, modulePath)); err != nil {
		t.Fatal(err)
	}
	wantRefusal(t, linked.submit(t, IntakeRequest{CheckDirty: true}), ReasonConfigOutsideHead)
}

func TestParseBatchCheck(t *testing.T) {
	oid := strings.Repeat("a", 40)
	for record, want := range map[string]string{
		oid + " blob 12":         "blob",
		oid + " tree 40":         "tree",
		oid + " commit 200":      "commit",
		oid + " submodule":       "submodule",
		"symlink 9":              "symlink",
		"dangling 4":             "dangling",
		"loop 4":                 "loop",
		"notdir 4":               "notdir",
		oid + ":dva.yml missing": "missing",
	} {
		got, err := parseBatchCheck(record)
		if err != nil || got != want {
			t.Errorf("parseBatchCheck(%q) = %q, %v; want %q", record, got, err, want)
		}
	}
	for _, record := range []string{"", oid, oid + " weird 3", "symlink"} {
		if got, err := parseBatchCheck(record); err == nil {
			t.Errorf("parseBatchCheck(%q) = %q, want an error", record, got)
		}
	}
}

// The drain runs the config of the requested commit, so intake must judge that
// config even when the worktree is on a commit with another one.
func TestSubmitQueueRequestReadsTheRequestedCommitConfig(t *testing.T) {
	t.Parallel()
	admission := intakeConfig
	noAdmission := strings.Replace(intakeConfig, `      admission:
        class: heavy
        priority: normal
        wait_timeout: 10s
`, "", 1)
	if noAdmission == admission {
		t.Fatal("the fixture config has no admission block to remove")
	}
	const override = "dva" + config.OverrideExt
	module := func(profile string) string {
		return strings.Replace(intakeConfig, "    full:\n", "    "+profile+":\n", 1)
	}
	modulePath := filepath.Join(config.DotDirName, "extra.yml")

	for name, tc := range map[string]struct {
		requested, worktree map[string]string
		profile             string
		reason              string
	}{
		"admission only in the requested commit": {
			requested: map[string]string{config.FileName: admission},
			worktree:  map[string]string{config.FileName: noAdmission},
		},
		"admission only in the worktree": {
			requested: map[string]string{config.FileName: noAdmission},
			worktree:  map[string]string{config.FileName: admission},
			reason:    ReasonAdmissionRequired,
		},
		"profile only in the requested module": {
			requested: map[string]string{config.FileName: "modules: [extra]\n", modulePath: module("moved")},
			worktree:  map[string]string{config.FileName: "modules: [extra]\n", modulePath: module("other")},
			profile:   "moved",
		},
		"admission only in the requested override": {
			requested: map[string]string{config.FileName: noAdmission, override: admission},
			worktree:  map[string]string{config.FileName: noAdmission, override: noAdmission},
		},
		"unreadable config only in the requested commit": {
			requested: map[string]string{config.FileName: "ci: [\n"},
			worktree:  map[string]string{config.FileName: admission},
			reason:    ReasonConfigError,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIntakeFixture(t, tc.requested)
			requested := headOf(t, f.root)
			for path, data := range tc.worktree {
				writeTreeFile(t, filepath.Join(f.root, path), data)
			}
			commitIntakeFixture(t, f.root, "change the config")

			res := f.submit(t, IntakeRequest{Head: requested, Profile: tc.profile})
			if tc.reason == "" {
				if res.Intake != IntakeRecorded || res.Record == nil {
					t.Fatalf("result = %+v, want a recorded request", res)
				}
				return
			}
			wantRefusal(t, res, tc.reason)
			if !strings.Contains(res.Detail, requested) {
				t.Errorf("detail %q does not name the commit %s", res.Detail, requested)
			}
		})
	}
}

func TestStagedQueueSnapshot(t *testing.T) {
	f := newIntakeFixture(t, nil)
	parent := headOf(t, f.root)
	in := IntakeRequest{Staged: true, Base: parent, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
	input := filepath.Join(f.root, "src/input")
	writeIntakeFile(t, input, "staged\n")
	if err := runGit(f.root, "add", "src/input"); err != nil {
		t.Fatal(err)
	}
	writeIntakeFile(t, input, "unstaged\n")
	writeIntakeFile(t, filepath.Join(f.root, "untracked"), "excluded\n")
	got := f.submit(t, in)
	if got.Record == nil || got.State != RequestPending {
		t.Fatalf("staged intake: %+v", got)
	}
	r := got.Record
	git := func(args ...string) string {
		t.Helper()
		out, err := requestGitOutput(t.Context(), f.root, args...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(out)
	}
	ref := "refs/dva/ci/staged/" + r.ID
	if r.QueuePolicy != "all" || r.StagedParent != parent || r.Base != parent || r.Head == parent || git("rev-parse", r.Head+"^") != parent || git("rev-parse", ref) != r.Head || git("write-tree") != r.StagedTree || git("rev-parse", r.Head+"^{tree}") != r.StagedTree || headOf(t, f.root) != parent {
		t.Fatalf("snapshot binding: %+v", r)
	}
	if git("show", r.Head+":src/input") != "staged" || git("show", ":src/input") != "staged" || git("ls-tree", r.Head, "untracked") != "" {
		t.Fatal("wrong snapshot contents")
	}
	checkStagedDrain(t, f, *r)
	if again := f.submit(t, in); again.Intake != IntakeLive || again.Record.ID != r.ID {
		t.Fatalf("did not join: %+v", again)
	}
	if err := runGit(f.root, "add", "src/input"); err != nil {
		t.Fatal(err)
	}
	next := f.submit(t, in)
	if next.Record == nil || next.Record.Head == r.Head || git("show", ref+":src/input") != "staged" {
		t.Fatalf("changed snapshot: %+v", next)
	}
	if _, err := f.store.Cancel(r.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if git("for-each-ref", "--format=%(refname)", ref) != "" {
		t.Fatal("terminal snapshot ref retained")
	}
}

func TestStagedCleanupFailureDoesNotStopDrain(t *testing.T) {
	f := newIntakeFixture(t, nil)
	submit := func(name string) *QueueRequestRecord {
		t.Helper()
		writeIntakeFile(t, filepath.Join(f.root, "src/input"), name)
		if err := runGit(f.root, "add", "src/input"); err != nil {
			t.Fatal(err)
		}
		result := f.submit(t, IntakeRequest{Staged: true, QueueIntent: QueueIntent{QueuePurpose: "user"}})
		if result.Record == nil {
			t.Fatalf("submit: %+v", result)
		}
		return result.Record
	}
	missing := submit("missing")
	cancelled := submit("cancel")
	other := newIntakeFixture(t, map[string]string{"other": "repo"})
	other.store = f.store
	next := other.submit(t, IntakeRequest{CheckDirty: true})
	if next.Record == nil {
		t.Fatalf("second repo: %+v", next)
	}
	if err := os.Rename(filepath.Join(f.root, ".git"), filepath.Join(f.root, "moved.git")); err != nil {
		t.Fatal(err)
	}
	d := drainer{paths: drainPaths{Store: f.store}, sched: &Schedule{MaxAttempts: 1}}
	for _, r := range []*QueueRequestRecord{missing, next.Record} {
		outcome := d.finish(*r, drainResult{State: RequestSkipped, Reason: ReasonUnreachable}, outcomeDone)
		if outcome.kind != outcomeDone {
			t.Fatalf("drain stopped: %+v", outcome)
		}
		stored, err := f.store.Get(r.ID)
		if err != nil || stored.State != RequestSkipped || stored.Reason != ReasonUnreachable {
			t.Fatalf("stored: %+v %v", stored, err)
		}
	}
	if r, err := f.store.Cancel(cancelled.ID, "done"); err != nil || r.State != RequestCancelled {
		t.Fatalf("cancel: %+v %v", r, err)
	}
}

func checkStagedDrain(t *testing.T, f intakeFixture, r QueueRequestRecord) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "checkout")
	if err := runGit(f.root, "worktree", "add", "--detach", dir, r.Head); err != nil {
		t.Fatal(err)
	}
	dc, _, skip := resolveDrainConfig(t.Context(), r, dir, nil)
	if skip != nil || dc.opts.stagedHead != r.Head {
		t.Fatalf("staged input missing: head=%q skip=%+v", dc.opts.stagedHead, skip)
	}
	// The staged environment changes step semantics even for the same object.
	ordinary := f.submit(t, IntakeRequest{Head: r.Head, Base: r.Base, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	if ordinary.Record == nil || ordinary.Record.Key == r.Key || ordinary.Record.StagedInput {
		t.Fatalf("explicit head reused staged result: %+v", ordinary)
	}
	legacy := r
	legacy.StagedInput = false
	legacy.Key = ordinary.Record.Key
	old, _, skip := resolveDrainConfig(t.Context(), legacy, dir, nil)
	if skip != nil || old.opts.stagedHead != "" {
		t.Fatalf("legacy checkout changed: head=%q skip=%+v", old.opts.stagedHead, skip)
	}
	for _, field := range []string{"parent", "tree", "key"} {
		bad := r
		switch field {
		case "parent":
			bad.StagedParent = r.Head
		case "tree":
			bad.StagedTree = r.Head
		case "key":
			bad.Key = legacy.Key
		}
		if _, _, skip := resolveDrainConfig(t.Context(), bad, dir, nil); skip == nil {
			t.Fatalf("accepted wrong %s", field)
		}
	}
}

func TestPushUsesDevQueueIdentity(t *testing.T) {
	f := newIntakeFixture(t, map[string]string{config.FileName: strings.Replace(intakeConfig, "    full:", "    dev:", 1)})
	a := f.submit(t, IntakeRequest{Profile: "push", CheckDirty: true})
	b := f.submit(t, IntakeRequest{Profile: "dev", CheckDirty: true})
	if a.Record == nil || b.Record == nil || a.Record.Profile != "dev" || a.Record.ID != b.Record.ID {
		t.Fatalf("push and dev should share the request: %+v %+v", a, b)
	}
}
