package cirun

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadStoredLog(t *testing.T) {
	dir := t.TempDir()
	id := "0123456789abcdef0123456789abcdef"
	logs := filepath.Join(dir, "logs")
	if err := os.Mkdir(logs, 0700); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte("archive")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logs, id+".log.gz"), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadStoredLog(dir, id)
	if err != nil || string(got) != "archive" {
		t.Fatalf("archive: %q %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(logs, id+".log"), []byte("active"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = ReadStoredLog(dir, id)
	if err != nil || string(got) != "active" {
		t.Fatalf("active: %q %v", got, err)
	}
}

func TestLogRetentionConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	cfg, err := LoadLogRetentionConfig()
	if err != nil || cfg.BudgetMiB != 1024 || cfg.SuccessDays != 7 || cfg.FailureDays != 30 {
		t.Fatalf("%+v %v", cfg, err)
	}
	if err := os.Mkdir(filepath.Join(root, "dva"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dva", "ci-log-retention.json"), []byte(`{"budget_mib":200}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err = LoadLogRetentionConfig()
	if err != nil || cfg.BudgetMiB != 200 || cfg.SuccessDays != 7 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestLogArchiveRoundTripAndRetention(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.Mkdir(logs, 0700); err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef"
	name := filepath.Join(logs, id+".log")
	payload := bytes.Repeat([]byte("test log\n"), 1024)
	if err := os.WriteFile(name, payload, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	receipt := Report{ID: id, Status: "failed", LogPath: name, StartedAt: now.Add(-time.Hour), FinishedAt: now}
	if err := writeReport(dir, receipt); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, id+".json")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ManageLogs(dir, id, false, now.Add(8*24*time.Hour)); err == nil {
		t.Fatal("failure retention ignored")
	}
	later := now.Add(31 * 24 * time.Hour)
	plan, err := ManageLogs(dir, "", false, later)
	if err != nil || plan.Candidates != 1 || plan.Archived != "" {
		t.Fatalf("preview %+v: %v", plan, err)
	}
	if _, err := ManageLogs(dir, id, true, later); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name + ".gz"); !os.IsNotExist(err) {
		t.Fatal("preview wrote archive")
	}
	result, err := ManageLogs(dir, id, false, later)
	if err != nil || result.Archived != id {
		t.Fatalf("archive %+v: %v", result, err)
	}
	if _, err := os.Stat(name); !os.IsNotExist(err) {
		t.Fatal("raw log retained")
	}
	got, err := ReadStoredLog(dir, id)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("lost log: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(after, original) {
		t.Fatal("changed receipt")
	}
}

func TestLogPolicyRejectsUnsafeOverrides(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	if err := os.Mkdir(filepath.Join(root, "dva"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{`null`, `{"success_days":null}`, `{"budget_mib":1,"budget_mib":2}`, `{"failure_days":99999999}`, `{"bogus":1}`} {
		if err := os.WriteFile(filepath.Join(root, "dva", "ci-log-retention.json"), []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadLogRetentionConfig(); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
}

func TestInventoryRecognizesOnlyVerifiedMigration(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := t.TempDir()
	state := filepath.Join(root, "sb", "dva", "ci")
	logs := filepath.Join(state, "logs")
	if err := os.MkdirAll(logs, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "dva")
	if err := os.Symlink("sb/dva", alias); err != nil {
		t.Fatal(err)
	}
	id := "0123456789abcdef0123456789abcdef"
	file := filepath.Join(logs, id+".log")
	if err := os.WriteFile(file, []byte("evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	r := Report{ID: id, Status: "succeeded", LogPath: filepath.Join(alias, "ci", "logs", id+".log"), StartedAt: now.Add(-time.Minute), FinishedAt: now}
	if err := writeReport(state, r); err != nil {
		t.Fatal(err)
	}
	preview := func(at time.Time) LogInventory {
		t.Helper()
		x, err := ManageLogs(state, "", false, at)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	later := now.Add(8 * 24 * time.Hour)
	early := preview(now)
	if early.Protection["within_retention"].Files != 1 || early.Candidates != 0 {
		t.Fatalf("early: %+v", early)
	}
	got := preview(later)
	if got.Migrated != 1 || got.Candidates != 1 || got.CandidateBytes != 8 || got.Protected != 0 || got.BudgetBytes != 1024<<20 {
		t.Fatalf("inventory: %+v", got)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if n, ok := logAllocated(info); ok && (got.Allocated == nil || *got.Allocated != n || got.BudgetBasis != "allocated") {
		t.Fatalf("allocation: %+v", got)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sb", filepath.Join(root, "indirect")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("indirect/dva", alias); err != nil {
		t.Fatal(err)
	}
	denied := preview(later)
	if denied.Candidates != 0 || denied.Protected != 1 || denied.Protection["path_mismatch"].Bytes != 8 {
		t.Fatalf("untrusted alias: %+v", denied)
	}
	if _, err := ManageLogs(state, id, false, later); err == nil {
		t.Fatal("accepted redirected alias")
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitSuccessBatch(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	logs := filepath.Join(dir, "logs")
	for _, p := range []string{logs, filepath.Join(root, "dva")} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	later := now.Add(31 * 24 * time.Hour)
	ids := []string{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "cccccccccccccccccccccccccccccccc"}
	for i, id := range ids {
		name := filepath.Join(logs, id+".log")
		if err := os.WriteFile(name, bytes.Repeat([]byte("x"), 65536*(i+1)), 0600); err != nil {
			t.Fatal(err)
		}
		status := "succeeded"
		if i == 2 {
			status = "failed"
		}
		if err := writeReport(dir, Report{ID: id, Status: status, LogPath: name, StartedAt: now.Add(-time.Hour), FinishedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"null", "6", "-1", "0", "1"} {
		if err := os.WriteFile(filepath.Join(root, "dva", "ci-log-retention.json"), []byte(`{"automatic_success_limit":`+n+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		plan, err := ApplyLogPolicy(dir, true, later)
		if n != "1" {
			if err == nil {
				t.Fatal("accepted disabled or invalid limit", n)
			}
			continue
		}
		if err != nil || len(plan.PolicySelected) != 1 || plan.PolicySelected[0] != ids[1] || len(plan.PolicyArchived) != 0 {
			t.Fatal(plan, err)
		}
	}
	result, err := ApplyLogPolicy(dir, false, later)
	if err != nil || len(result.PolicyArchived) != 1 || result.PolicyArchived[0] != ids[1] {
		t.Fatal(result, err)
	}
	for _, id := range []string{ids[0], ids[2]} {
		if _, err := os.Stat(filepath.Join(logs, id+".log")); err != nil {
			t.Fatal(err)
		}
	}
}
