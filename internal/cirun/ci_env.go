package cirun

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// subprojectEnv drops any inherited config.CISubprojectEnv and exports the
// --subproject value only when one was given, so an ambient or env_file value
// can never stand in for the flag. The name is the only thing DVA adds: the
// root's own steps decide what scoping it means, so DVA neither selects task
// cards nor knows the board tool that does.
func subprojectEnv(env []string, subproject string) []string {
	prefix := config.CISubprojectEnv + "="
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	if subproject != "" {
		out = append(out, prefix+subproject)
	}
	return out
}

func ciEnv(base []string, add map[string]string, workers int) []string {
	m := map[string]string{}
	for _, e := range base {
		if i := strings.IndexByte(e, '='); i > 0 {
			if e[:i] == config.CICompositionEnv {
				continue
			}
			m[e[:i]] = e[i+1:]
		}
	}
	if workers < 1 {
		workers = 1
	}
	m["DVA_CI_JOBS"] = fmt.Sprint(workers)
	for _, key := range []string{"GOMAXPROCS", "CARGO_BUILD_JOBS", "RUST_TEST_THREADS"} {
		if m[key] == "" {
			if key == "CARGO_BUILD_JOBS" {
				m[key] = fmt.Sprint(workers)
			} else {
				m[key] = "1"
			}
		}
	}
	if _, jobs := resourceadmission.GoFlags(m["GOFLAGS"], 0); jobs == 0 && !strings.Contains(" "+m["GOFLAGS"]+" ", " -p=") {
		m["GOFLAGS"] = strings.TrimSpace(m["GOFLAGS"] + " -p=1")
	}
	for k, v := range add {
		if k == "DVA_RESOURCE_WORKER_LIMIT" || k == "DVA_RESOURCE_SUPERVISED" || k == config.CIStagedHeadEnv || k == "DVA_CI_RUN_ID" || k == "DVA_CI_EVENTS_DIR" || k == "DVA_CI_STEP_NAME" || k == "DVA_CI_JOBS" || k == parentRunEnv || k == config.CISubprojectEnv || k == config.CICompositionEnv || k == config.CIFreshEnv || k == deadline.Env || k == deadline.BudgetEnv {
			continue
		}
		m[k] = v
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	if limit, err := strconv.Atoi(m["DVA_RESOURCE_WORKER_LIMIT"]); err == nil && limit > 0 {
		out = resourceadmission.CapWorkerEnvironment(out, limit)
	}
	return out
}

func setCIEnvironment(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return append(out, prefix+value)
}
