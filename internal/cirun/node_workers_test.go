package cirun

import (
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestNodeWorkerControl(t *testing.T) {
	for _, tc := range []struct {
		in, out, control   string
		requested, applied int
	}{
		{"jest", "jest --maxWorkers=1", "supplied", 0, 1},
		{"pnpm exec jest -w 8 -- foo", "pnpm exec jest --maxWorkers=2 -- foo", "capped", 8, 2},
		{"jest --runInBand", "jest --runInBand", "serial", 1, 1},
		{"vitest run --maxWorkers=1", "vitest run --maxWorkers=1", "preserved", 1, 1},
		{"playwright test -j 4", "playwright test --workers=2", "capped", 4, 2},
		{"node --test file.js", "node --test --test-concurrency=1 file.js", "supplied", 0, 1},
		{"pnpm -r run build --workspace-concurrency=8", "pnpm -r --workspace-concurrency=1 run build --workspace-concurrency=8", "supplied", 0, 1},
		{"pnpm -r --workspace-concurrency=6 run build -w 5", "pnpm -r --workspace-concurrency=2 run build -w 5", "capped", 6, 2},
		{"pnpm -r test", "pnpm -r --workspace-concurrency=1 test", "supplied", 0, 1},
	} {
		out, b := nodeCommand(tc.in, 2)
		if out != tc.out || b.Applied != tc.applied || b.Requested != tc.requested || b.Control != tc.control {
			t.Errorf("%q -> %q %+v", tc.in, out, b)
		}
	}
	for _, run := range []string{"jest && echo ok", "jest --maxWorkers=20%", "jest -w 3 -w 1", "pnpm test", "node script.js", "jest --maxWorkers=$JOBS", "jest --runInBand -w 2", "jest --maxWorkers=0", "pnpm -r --parallel test", "pnpm -r run --parallel build", "pnpm -r run --filter foo build", "pnpm -r exec test", "pnpm -r --workspace-concurrency=5 run --parallel test", "jest\necho hi"} {
		if out, b := nodeCommand(run, 2); out != run || b.Control != "unknown" || b.Applied != 0 {
			t.Errorf("%q -> %q %+v", run, out, b)
		}
	}
}

func TestNodeBudgetPreview(t *testing.T) {
	jobs := 4
	p := profile(config.CIStep{Name: "direct", Run: "jest --maxWorkers=3"}, config.CIStep{Name: "script", Run: "./test.sh", Environment: map[string]string{"DVA_NODE_RUNNER": "jest"}})
	p.ToolJobs = &jobs
	rows := WorkerPlan(p, []string{"DVA_RESOURCE_WORKER_LIMIT=1"})
	if b := rows[0].WorkerBudget; b.Node.Applied != 1 || b.DVAJobs != 1 || b.Node.Requested != 3 {
		t.Fatal(b)
	}
	if b := rows[1].WorkerBudget; b.Node.Runner != "jest" || b.Node.Control != "unknown" || b.DVAJobs != 1 {
		t.Fatal(b)
	}
}
