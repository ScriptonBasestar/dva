package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// policyPath is read from the target commit, never from the candidate, so a
// candidate cannot change the rules it is judged by.
const policyPath = ".ce/readiness/ci-evidence.json"

// selectorPaths are the target files whose bytes decide how evidence is
// produced and checked; their digest is the v3 selectorDigest.
var selectorPaths = []string{".ce/readiness/ci-evidence", "tools/cievidence/"}

type policy struct {
	SchemaVersion    int      `json:"schemaVersion"`
	RepositoryID     string   `json:"repositoryId"`
	Profile          string   `json:"profile"`
	GitHubRepository string   `json:"githubRepository"`
	Workflow         string   `json:"workflow"`
	Event            string   `json:"event"`
	RequiredJobs     []string `json:"requiredJobs"`
	ProtectedPaths   []string `json:"protectedPaths"`
}

var (
	githubRepoPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	workflowPattern   = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9_.-]+\.ya?ml$`)
	plainPathPattern  = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
)

// candidate is everything about S and T that the evidence binds to.
type candidate struct {
	args          arguments
	policy        policy
	policyRaw     []byte
	sourceTree    string
	changed       []string
	workflowBlob  []byte
	selectorFiles []configFile
}

func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "GIT_OPTIONAL_LOCKS=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func gitLine(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := git(ctx, dir, args...)
	return strings.TrimSpace(string(out)), err
}

func commonDir(ctx context.Context, dir string) (string, error) {
	raw, err := gitLine(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(raw)
}

// loadCandidate checks the checkout layout and reads every bound input.
// requireTargetCwd demands that the running code is the target's own copy,
// which is how CE runs the verifier (a pinned detached checkout of T).
func loadCandidate(ctx context.Context, args arguments, requireTargetCwd bool) (*candidate, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	if requireTargetCwd {
		head, err := gitLine(ctx, cwd, "rev-parse", "HEAD")
		if err != nil {
			return nil, err
		}
		if head != args.targetSHA {
			return nil, fmt.Errorf("verifier checkout HEAD %s is not the target %s", head, args.targetSHA)
		}
	}
	sourceHead, err := gitLine(ctx, args.sourceDir, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	if sourceHead != args.sourceSHA {
		return nil, fmt.Errorf("source checkout HEAD %s is not the source %s", sourceHead, args.sourceSHA)
	}
	cwdCommon, err := commonDir(ctx, cwd)
	if err != nil {
		return nil, err
	}
	sourceCommon, err := commonDir(ctx, args.sourceDir)
	if err != nil {
		return nil, err
	}
	if cwdCommon != sourceCommon {
		return nil, errors.New("source and target checkouts do not share one repository")
	}
	for _, sha := range []string{args.sourceSHA, args.targetSHA} {
		resolved, err := gitLine(ctx, cwd, "rev-parse", "--verify", "--quiet", sha+"^{commit}")
		if err != nil || resolved != sha {
			return nil, fmt.Errorf("%s is not a commit in this repository", sha)
		}
	}
	// CI tested the tree of S. Only a fast-forward lands exactly that tree,
	// so S must descend from T.
	base, err := gitLine(ctx, cwd, "merge-base", args.sourceSHA, args.targetSHA)
	if err != nil {
		return nil, err
	}
	if base != args.targetSHA {
		return nil, fmt.Errorf("source %s does not descend from target %s; rebase it and let CI run again", args.sourceSHA, args.targetSHA)
	}
	c := &candidate{args: args}
	if c.policyRaw, err = git(ctx, cwd, "cat-file", "blob", args.targetSHA+":"+policyPath); err != nil {
		return nil, fmt.Errorf("target declares no %s: %w", policyPath, err)
	}
	if c.policy, err = decodePolicy(c.policyRaw); err != nil {
		return nil, err
	}
	if c.sourceTree, err = gitLine(ctx, cwd, "rev-parse", args.sourceSHA+"^{tree}"); err != nil {
		return nil, err
	}
	raw, err := git(ctx, cwd, "diff", "--no-renames", "--name-only", "-z", args.targetSHA, args.sourceSHA)
	if err != nil {
		return nil, err
	}
	for path := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		if path != "" {
			c.changed = append(c.changed, path)
		}
	}
	slices.Sort(c.changed)
	for _, path := range c.changed {
		if protected(path, c.policy.ProtectedPaths) {
			return nil, fmt.Errorf("candidate changes protected path %s; CI it defines cannot vouch for itself, so integrate this unit by review", path)
		}
	}
	if c.workflowBlob, err = git(ctx, cwd, "cat-file", "blob", args.sourceSHA+":"+c.policy.Workflow); err != nil {
		return nil, err
	}
	if c.selectorFiles, err = trackedDigests(ctx, cwd, args.targetSHA, selectorPaths); err != nil {
		return nil, err
	}
	return c, nil
}

func decodePolicy(raw []byte) (policy, error) {
	var p policy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return policy{}, fmt.Errorf("%s: %w", policyPath, err)
	}
	if dec.More() {
		return policy{}, fmt.Errorf("%s: trailing data", policyPath)
	}
	switch {
	case p.SchemaVersion != 1:
		return policy{}, fmt.Errorf("%s: schemaVersion must be 1", policyPath)
	case p.RepositoryID == "" || p.Profile == "" || p.Profile == "independent-ai-review":
		return policy{}, fmt.Errorf("%s: repositoryId and a CI profile are required", policyPath)
	case !githubRepoPattern.MatchString(p.GitHubRepository):
		return policy{}, fmt.Errorf("%s: githubRepository must be OWNER/NAME", policyPath)
	case !workflowPattern.MatchString(p.Workflow):
		return policy{}, fmt.Errorf("%s: workflow must be a file under .github/workflows/", policyPath)
	case p.Event != "push":
		return policy{}, fmt.Errorf("%s: only the push event is supported", policyPath)
	case len(p.RequiredJobs) == 0 || !sortedUnique(p.RequiredJobs):
		return policy{}, fmt.Errorf("%s: requiredJobs must be a sorted, unique, non-empty list", policyPath)
	case len(p.ProtectedPaths) == 0 || !sortedUnique(p.ProtectedPaths):
		return policy{}, fmt.Errorf("%s: protectedPaths must be a sorted, unique, non-empty list", policyPath)
	case !plainPaths(p.ProtectedPaths):
		return policy{}, fmt.Errorf("%s: protectedPaths may only use A-Z a-z 0-9 . _ / - so case folding also covers Unicode normalisation", policyPath)
	}
	for _, path := range []string{policyPath, p.Workflow, selectorPaths[0], selectorPaths[1]} {
		if !protected(path, p.ProtectedPaths) {
			return policy{}, fmt.Errorf("%s: protectedPaths must cover %s", policyPath, path)
		}
	}
	return p, nil
}

// fold maps every rune to the smallest member of its Unicode simple-fold
// orbit, so two strings fold equal exactly when strings.EqualFold holds.
func fold(value string) string {
	return strings.Map(func(r rune) rune {
		smallest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			smallest = min(smallest, next)
		}
		return smallest
	}, value)
}

func plainPaths(values []string) bool {
	for _, value := range values {
		if !plainPathPattern.MatchString(value) {
			return false
		}
	}
	return true
}

func sortedUnique(values []string) bool {
	for i, value := range values {
		if value == "" || i > 0 && value <= values[i-1] {
			return false
		}
	}
	return true
}

// protected matches an exact path, or everything under an entry ending in "/",
// after case folding both sides. Folding refuses a path that only differs in
// case (a case-insensitive checkout would write it over the protected file).
// Entries use only A-Z a-z 0-9 . _ / - (decodePolicy), so folding also covers
// Unicode NFC: composition never yields one of those characters, and the only
// canonical singleton decomposition onto one of them, U+212A KELVIN SIGN to K,
// shares the simple-fold orbit of k and K. (The other singletons onto ASCII,
// U+037E and U+1FEF, map to ; and `, which entries cannot contain.) This
// avoids adding golang.org/x/text, which DVA does not depend on.
func protected(path string, entries []string) bool {
	path = fold(path)
	for _, entry := range entries {
		entry = fold(entry)
		if path == entry || strings.HasSuffix(entry, "/") && strings.HasPrefix(path, entry) {
			return true
		}
	}
	return false
}

// trackedDigests hashes the blobs of every tracked file under the given
// paths at commit, sorted by path.
func trackedDigests(ctx context.Context, dir, commit string, paths []string) ([]configFile, error) {
	raw, err := git(ctx, dir, append([]string{"ls-tree", "-r", "-z", "--full-tree", "--name-only", commit, "--"}, paths...)...)
	if err != nil {
		return nil, err
	}
	var files []configFile
	for path := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		if path == "" {
			continue
		}
		blob, err := git(ctx, dir, "cat-file", "blob", commit+":"+path)
		if err != nil {
			return nil, err
		}
		files = append(files, configFile{Path: path, SHA256: digest(blob)})
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("target %s tracks none of %s", commit, strings.Join(paths, ", "))
	}
	slices.SortFunc(files, func(a, b configFile) int { return strings.Compare(a.Path, b.Path) })
	return files, nil
}

func digest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
