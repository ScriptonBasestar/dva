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
