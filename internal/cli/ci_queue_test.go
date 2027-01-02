package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/spf13/cobra"
)

// queueFlags parses args into a command carrying the flags checkQueueFlags
// reads, bound to the same globals as ciCmd, so Changed reflects these args
// alone.
func queueFlags(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	oldPurpose, oldSeries := ciQueuePurpose, ciQueueSeries
	oldCumulative := ciRequireCumulative
	oldQueue, oldWait, oldSchedule, oldHead, oldBase, oldRerun := ciQueue, ciWait, ciSchedule, ciHead, ciBase, ciRerun
	oldLookup, oldDry, oldPlan, oldStatic, oldProject := ciLookup, dryRun, ciPlan, ciStaticOnly, ciProject
	t.Cleanup(func() {
		ciQueuePurpose, ciQueueSeries = oldPurpose, oldSeries
		ciRequireCumulative = oldCumulative
		ciQueue, ciWait, ciSchedule, ciHead, ciBase, ciRerun = oldQueue, oldWait, oldSchedule, oldHead, oldBase, oldRerun
		ciLookup, dryRun, ciPlan, ciStaticOnly, ciProject = oldLookup, oldDry, oldPlan, oldStatic, oldProject
	})
	ciQueue, ciWait, ciSchedule, ciHead, ciBase, ciRerun = false, 0, "", "", "", false
	ciLookup, dryRun, ciPlan, ciStaticOnly, ciProject = false, false, false, false, ""
	cmd := &cobra.Command{Use: "ci"}
	cmd.Flags().BoolVar(&ciQueue, "queue", false, "")
	cmd.Flags().DurationVar(&ciWait, "wait", 0, "")
	cmd.Flags().StringVar(&ciSchedule, "schedule", "", "")
	cmd.Flags().StringVar(&ciQueuePurpose, "queue-purpose", "", "")
	cmd.Flags().StringVar(&ciQueueSeries, "queue-series", "", "")
	cmd.Flags().StringVar(&ciHead, "head", "", "")
	cmd.Flags().StringVar(&ciBase, "base", "", "")
	cmd.Flags().BoolVar(&ciRerun, "rerun", false, "")
	cmd.Flags().BoolVar(&ciRequireCumulative, "require-cumulative", false, "")
	cmd.Flags().BoolVar(&ciLookup, "lookup", false, "")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "")
	cmd.Flags().BoolVar(&ciPlan, "plan", false, "")
	cmd.Flags().BoolVar(&ciStaticOnly, "static-only", false, "")
	cmd.Flags().StringVar(&ciProject, "project", "", "")
	if err := cmd.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestCheckQueueFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string // empty: accepted
	}{
		{nil, ""},
		{[]string{"--queue-purpose", "user"}, "--queue-purpose applies only"},
		{[]string{"--queue", "--queue-purpose", ""}, "--queue-purpose requires"},
		{[]string{"--queue", "--queue-series", ""}, "--queue-series requires"},
		{[]string{"--queue", "--wait", "1m", "--queue-series", "sample"}, "--wait cannot"},
		{[]string{"--queue", "--queue-purpose", "required"}, ""},
		{[]string{"--queue", "--wait", "30m"}, ""},
		{[]string{"--queue", "--wait", "30m", "--schedule", "/etc/s.json"}, ""},
		// The asynchronous intake (dva TASK-637).
		{[]string{"--queue"}, ""},
		{[]string{"--queue", "--rerun"}, ""},
		{[]string{"--queue", "--head", strings.Repeat("a", 40)}, ""},
		{[]string{"--queue", "--head", strings.Repeat("a", 40), "--rerun"}, ""},
		{[]string{"--queue", "--head", ""}, "--head requires a commit"},
		{[]string{"--queue", "--head", strings.Repeat("a", 40), "--base", strings.Repeat("b", 40)}, ""},
		{[]string{"--queue", "--base", ""}, "--base requires a commit"},
		{[]string{"--base", strings.Repeat("b", 40)}, "--base applies only with --queue"},
		{[]string{"--queue", "--wait", "30m", "--base", strings.Repeat("b", 40)}, "--wait cannot be combined with --base"},
		{[]string{"--queue", "--schedule", "/etc/s.json"}, "--schedule applies only with --queue --wait"},
		{[]string{"--queue", "--wait", "30m", "--head", strings.Repeat("a", 40)}, "--wait cannot be combined with --head"},
		{[]string{"--queue", "--wait", "30m", "--rerun"}, "--wait cannot be combined with --rerun"},
		{[]string{"--queue", "--lookup"}, "--queue cannot be combined with --lookup"},
		{[]string{"--queue", "--dry-run"}, "--queue cannot be combined with --dry-run"},
		{[]string{"--queue", "--plan"}, "--queue cannot be combined with --plan"},
		{[]string{"--queue", "--static-only"}, "--queue cannot be combined with --static-only"},
		{[]string{"--queue", "--project", "sub"}, "--queue cannot be combined with --project"},
		{[]string{"--queue", "--wait", "30m", "--project", "sub"}, "--queue cannot be combined with --project"},
		{[]string{"--queue=false"}, "--queue=false"},
		{[]string{"--wait", "30m"}, "--wait applies only with --queue"},
		{[]string{"--schedule", "/etc/s.json"}, "--schedule applies only with --queue"},
		{[]string{"--head", strings.Repeat("a", 40)}, "--head applies only with --queue"},
		{[]string{"--rerun"}, "--rerun applies only with --queue"},
		{[]string{"--queue", "--require-cumulative"}, ""},
		{[]string{"--require-cumulative"}, "--require-cumulative applies only with --queue"},
		{[]string{"--queue", "--wait", "30m", "--require-cumulative"}, "--wait cannot be combined with --require-cumulative"},
		{[]string{"--queue", "--wait", "0s"}, "positive duration"},
		{[]string{"--queue", "--wait", "-1m"}, "positive duration"},
		{[]string{"--queue", "--wait", "1m", "--schedule", ""}, "requires a path"},
	} {
		err := checkQueueFlags(queueFlags(t, tc.args...))
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%q: err = %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestQueueRequestReadsScheduleAndKeySource(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte("ci:\n  profiles:\n    full:\n      timeout: 1m\n      steps:\n        - name: unit\n          run: \"true\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	schedule := filepath.Join(dir, "schedule.json")
	if err := os.WriteFile(schedule, []byte(`{"version":1,"timezone":"Asia/Seoul","windows":[{"start":"02:00","end":"08:00","mode":"open"},{"start":"08:00","end":"09:00","mode":"load"},{"start":"09:00","end":"16:00","mode":"focus"},{"start":"16:00","end":"02:00","mode":"load"}],"load":{"max_load5_per_cpu":0.25,"max_swap_used_bytes":8589934592},"grace":"5s","min_wait":"1m","try_wait":"30s","retry_interval":"1m","watchdog_interval":"10s","retention":"168h","max_attempts":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	queueFlags(t, "--queue", "--wait", "5m")
	env := &config.EnvInputReport{Entries: []config.EnvInputEntry{
		{File: ".env", Resolved: filepath.Join(dir, ".env"), Status: config.EnvInputLoaded},
		{File: "/opt/x.env", Resolved: "/opt/x.env", Status: config.EnvInputSkipped},
	}}

	t.Setenv(cirun.ScheduleEnv, "")
	if _, err := queueRequest(c, env); err == nil || !strings.Contains(err.Error(), cirun.ScheduleEnv) {
		t.Fatalf("no schedule: err = %v", err)
	}
	t.Setenv(cirun.ScheduleEnv, schedule)
	req, err := queueRequest(c, env)
	if err != nil {
		t.Fatal(err)
	}
	if req.Wait != 5*time.Minute || req.Schedule == nil || req.Key.ConfigFile != c.FilePath() {
		t.Fatalf("request %+v", req)
	}
	if got := req.Key.EnvFiles; len(got) != 2 || !got[0].Present || got[1].Present || got[1].Path != "/opt/x.env" {
		t.Fatalf("env files %+v", got)
	}
	ciSchedule = filepath.Join(dir, "missing.json")
	if _, err := queueRequest(c, env); err == nil {
		t.Fatal("--schedule did not take precedence over the environment")
	}
	ciSchedule = ""
	env.Entries[0].Resolved = ""
	if _, err := queueRequest(c, env); err == nil || !strings.Contains(err.Error(), "did not resolve") {
		t.Fatalf("unresolved env_file: err = %v", err)
	}
}
