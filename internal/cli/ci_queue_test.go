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

// queueFlags parses args into a command carrying only the queue flags, bound to
// the same globals as ciCmd, so Changed reflects these args alone.
func queueFlags(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	oldQueue, oldWait, oldSchedule := ciQueue, ciWait, ciSchedule
	t.Cleanup(func() { ciQueue, ciWait, ciSchedule = oldQueue, oldWait, oldSchedule })
	ciQueue, ciWait, ciSchedule = false, 0, ""
	cmd := &cobra.Command{Use: "ci"}
	cmd.Flags().BoolVar(&ciQueue, "queue", false, "")
	cmd.Flags().DurationVar(&ciWait, "wait", 0, "")
	cmd.Flags().StringVar(&ciSchedule, "schedule", "", "")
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
		{[]string{"--queue", "--wait", "30m"}, ""},
		{[]string{"--queue", "--wait", "30m", "--schedule", "/etc/s.json"}, ""},
		{[]string{"--queue"}, "TASK-635"},
		{[]string{"--queue=false"}, "--queue=false"},
		{[]string{"--wait", "30m"}, "--wait applies only with --queue"},
		{[]string{"--schedule", "/etc/s.json"}, "--schedule applies only with --queue"},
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
