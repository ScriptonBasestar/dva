package cirun

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

type retryPlan struct {
	before string
	hits   map[string]ReuseReport
}

// Do not infer the command behind shell expansion, a pipeline or a wrapper.
// Keep the existing explicit reuse contract for complex tools and outputs.
var simpleRetryCommand = regexp.MustCompile(`^[A-Za-z0-9_+.-]+( +[A-Za-z0-9_+.,:=/-]+)*$`)

// Recognize only complete, read-only predicates. A hash of a launcher
// says nothing about programs invoked behind it. Shell builtins are
// covered by retryKey. Comparisons must use the OS utility directly.
func retryPredicate(root string, words, env []string) string {
	var files []string
	switch words[0] {
	case "true", "false":
		if len(words) == 1 {
			return words[0]
		}
		return ""
	case "test":
		if len(words) != 3 || (words[1] != "-s" && words[1] != "-f") {
			return ""
		}
		files = words[2:]
	case "cmp", "diff":
		files = words[1:]
		if len(files) == 3 && ((words[0] == "cmp" && files[0] == "-s") || (words[0] == "diff" && files[0] == "-u")) {
			files = files[1:]
		}
		if len(files) != 2 {
			return ""
		}
	default:
		return ""
	}
	for _, arg := range files {
		if !filepath.IsLocal(arg) || strings.HasPrefix(arg, "-") || filepath.Clean(arg) != arg {
			return ""
		}
		path := filepath.Join(root, arg)
		real, err := filepath.EvalSymlinks(path)
		if err != nil || real != path {
			return ""
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return ""
		}
	}
	if words[0] == "test" {
		return "test"
	}
	path, err := lookupReuseTool(words[0], environmentMap(env)["PATH"], root)
	if err != nil {
		return ""
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || path != "/usr/bin/"+words[0] {
		return ""
	}
	digest, err := hashPath(path)
	if err != nil {
		return ""
	}
	return path + "\x00" + digest
}

func (p retryPlan) inputs(ctx context.Context, root string, s config.CIStep, env []string, workers int) string {
	if p.before == "" || s.Reuse != nil || s.HostSlot || s.ChildCI != "" || s.OCI != nil || s.Condition != nil || s.Workdir != "" || !simpleRetryCommand.MatchString(s.Run) {
		return ""
	}
	words := strings.Fields(s.Run)
	tool := retryPredicate(root, words, ciEnv(env, s.Environment, workers))
	if tool == "" {
		return ""
	}
	// At dispatch all producers have run. Git's ordinary input fingerprint
	// excludes ignored artifacts, so refuse any untracked entries, including
	// ignored directories. Never trust the mere presence of a warm target.
	extras, err := gitStdout(ctx, root, "ls-files", "--others", "--directory", "-z")
	if err != nil || len(extras) > 0 {
		return ""
	}
	if digest, _, err := fingerprintInputs(ctx, root); err != nil || digest != p.before {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(p.before+"\x00"+s.Run+"\x00"+tool)))
}
