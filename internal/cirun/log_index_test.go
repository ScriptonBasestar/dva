package cirun

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLogIndexReconciliation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	for _, sub := range []string{"dva", "logs"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg := filepath.Join(dir, "dva", "ci-log-retention.json")
	index := filepath.Join(dir, logIndexName)
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	now := time.Now().UTC()
	later := now.Add(31 * 24 * time.Hour)
	for _, v := range []string{"null", "0", "1025"} {
		write(cfg, []byte(`{"automatic_success_limit":3,"automatic_input_mib":`+v+"}"))
		if _, err := ApplyLogPolicy(dir, true, later); err == nil {
			t.Fatal("accepted invalid input limit", v)
		}
	}
	write(cfg, []byte(`{"automatic_success_limit":3,"automatic_input_mib":1,"budget_mib":1}`))
	publish := func(id string, size int, when time.Time) {
		t.Helper()
		path := filepath.Join(dir, "logs", id+".log")
		write(path, bytes.Repeat([]byte("x"), size))
		if err := writeReport(dir, Report{ID: id, Status: "succeeded", LogPath: path, StartedAt: when.Add(-time.Hour), FinishedAt: when}); err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{path, filepath.Join(dir, id+".json")} {
			if err := os.Chtimes(p, when, when); err != nil {
				t.Fatal(err)
			}
		}
	}
	newer, older, extra := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32)
	publish(newer, 800<<10, now)
	publish(older, 700<<10, now.Add(-time.Hour))
	plan, err := ApplyLogPolicy(dir, true, later)
	if err != nil || plan.IndexMode != "rebuild" || !plan.OverBudget || plan.PolicyInputBytes != 700<<10 || !slices.Equal(plan.PolicySelected, []string{older}) {
		t.Fatal(plan, err)
	}
	if _, err := os.Stat(index); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview created index", err)
	}
	result, err := ApplyLogPolicy(dir, false, later)
	if err != nil || !slices.Equal(result.PolicyArchived, []string{older}) {
		t.Fatal(result, err)
	}
	publish(extra, 600<<10, now.Add(time.Hour))
	before := read(index)
	warm, err := ApplyLogPolicy(dir, true, later)
	if err != nil || warm.IndexMode != "incremental" || !slices.Equal(warm.PolicySelected, []string{newer}) || !bytes.Equal(before, read(index)) {
		t.Fatal(warm, err)
	}
	exact, err := ManageLogs(dir, "", true, later)
	if err != nil || warm.Bytes != exact.Bytes || warm.Candidates != 2 || warm.Candidates != exact.Candidates {
		t.Fatal(warm, exact, err)
	}
	// Simulate an older writer replacing a receipt without notifying the index.
	receipt := filepath.Join(dir, newer+".json")
	write(receipt, bytes.ReplaceAll(read(receipt), []byte("succeeded"), []byte("failed")))
	result, err = ApplyLogPolicy(dir, false, later)
	if err != nil || !slices.Equal(result.PolicyArchived, []string{extra}) {
		t.Fatal(result, err)
	}
	if len(read(filepath.Join(dir, "logs", newer+".log"))) != 800<<10 {
		t.Fatal("failed log changed")
	}
	for _, at := range []time.Time{later.Add(indexLifetime), later} {
		if at.Equal(later) {
			write(index, []byte("broken"))
		}
		rebuilt, err := ApplyLogPolicy(dir, false, at)
		if err != nil || rebuilt.IndexMode != "rebuild" || len(rebuilt.PolicySelected) != 0 {
			t.Fatal(rebuilt, err)
		}
	}
	if err := os.Link(index, filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyLogPolicy(dir, false, later); err == nil {
		t.Fatal("accepted multiply linked index")
	}
}
