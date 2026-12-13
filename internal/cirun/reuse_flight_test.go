package cirun

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRepositoryReuseOneExecutionAcrossWorktrees(t *testing.T) {
	root, other, step, opts := repositoryFixture(t)
	step.Reuse.Outputs = nil
	// The ignored marker is test instrumentation, not an output a consumer needs.
	step.Run = "printf ran > artifact"
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	type result struct {
		report StepReport
		err    error
	}
	results := make(chan result, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for _, dir := range []string{root, other} {
		go func() {
			runCtx := context.WithValue(ctx, reuseRuntimeKey{}, reuseRuntime{runID: filepath.Base(dir)})
			ready.Done()
			ready.Wait()
			r, err := runReusableStep(runCtx, dir, step, opts.Env, 1, "", io.Discard, time.Now())
			results <- result{r, err}
		}()
	}
	first, second := <-results, <-results
	seen := map[string]int{}
	for _, res := range []result{first, second} {
		if res.err != nil || res.report.Reuse == nil {
			t.Fatalf("step: %+v %v", res.report, res.err)
		}
		seen[res.report.Reuse.Disposition]++
	}
	if seen["executed"] != 1 || seen["reused"] != 1 {
		t.Fatalf("dispositions: %v", seen)
	}
}

func TestRepositoryReuseWaitHonorsDeadline(t *testing.T) {
	root, _, step, opts := repositoryFixture(t)
	step.Reuse.Outputs = nil
	plan, err := reuseFor(t.Context(), root, step, ciEnv(opts.Env, step.Environment, 1))
	if err != nil {
		t.Fatal(err)
	}
	lock, _, err := waitLock(t.Context(), filepath.Dir(plan.cache), "reuse", plan.key)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(lock)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	r, err := runReusableStep(ctx, root, step, opts.Env, 1, "", io.Discard, time.Now())
	if !errors.Is(err, context.DeadlineExceeded) || r.Status != "timed_out" {
		t.Fatalf("wait: %+v %v", r, err)
	}
	if _, err := os.Stat(filepath.Join(root, "artifact")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected command execution: %v", err)
	}
}
