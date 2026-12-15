//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestDrainJUnitRetention(t *testing.T) {
	const name = "out/TEST-example.xml"
	const raw = "<?xml version=\"1.0\"?>\n<testsuite><testcase name=\"example\"/></testsuite>\n"
	for _, tc := range []struct{ status, state string }{{"succeeded", RequestPass}, {"failed", RequestFail}} {
		t.Run(tc.status, func(t *testing.T) {
			spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_junit: ["+name+"]\n", 1)
			d := newDrainFixtureWith(t, map[string]string{config.FileName: spec})
			d.stubRun(t, tc.status, false)
			run := drainRun
			drainRun = func(ctx context.Context, o Options) (Report, error) {
				writeIntakeFile(t, filepath.Join(o.Root, name), raw)
				return run(ctx, o)
			}
			d.drain(t, t.Context())
			r := d.record(t)
			e := r.JUnit
			if r.State != tc.state || e == nil || e.Status != "stored" || e.Attempt != 1 || e.Files != 1 || e.RunID+".json" != filepath.Base(r.Receipt) {
				t.Fatalf("state=%s evidence=%+v", r.State, e)
			}
			if _, err := os.Stat(d.runs[0].Root); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("worktree not reclaimed")
			}
			info, err := os.Stat(e.Archive)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("archive mode: %v %v", info, err)
			}
			data, err := os.ReadFile(e.Archive)
			sum := sha256.Sum256(data)
			if err != nil || hex.EncodeToString(sum[:]) != e.SHA256 {
				t.Fatal("digest mismatch")
			}
			z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
			if err != nil || len(z.File) != 1 || z.File[0].Name != name {
				t.Fatalf("archive: %v", err)
			}
			f, err := z.File[0].Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(f)
			if f.Close() != nil || err != nil || string(b) != raw {
				t.Fatal("original XML not preserved")
			}
			for _, apply := range []bool{false, true} {
				n, err := d.paths.Store.purgeFinished(time.Hour, r.FinishedAt.Add(2*time.Hour), apply)
				if err != nil || n != 1 {
					t.Fatalf("purge: %d %v", n, err)
				}
				if _, err = os.Stat(e.Archive); errors.Is(err, os.ErrNotExist) != apply {
					t.Fatalf("purge apply=%v: %v", apply, err)
				}
			}
		})
	}
}

func TestQueueJUnitRejectsUntrustedOrIncompleteFiles(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t)
	id := submitTestRecord(t, store, "junit").ID
	report := Report{ID: strings.Repeat("a", 32)}
	writeIntakeFile(t, filepath.Join(root, "old.xml"), "<testsuite/>")
	capture := prepareJUnit(root, []string{"old.xml", "link.xml", "hard.xml", "missing.xml", "bad.xml", "large.xml", "good.xml"})
	writeIntakeFile(t, filepath.Join(root, "bad.xml"), "<testsuite/><testsuite/>")
	writeIntakeFile(t, filepath.Join(root, "large.xml"), "<testsuite>"+strings.Repeat(" ", junitLimit)+"</testsuite>")
	if err := os.Symlink("old.xml", filepath.Join(root, "link.xml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(root, "old.xml"), filepath.Join(root, "hard.xml")); err != nil {
		t.Fatal(err)
	}
	if e := capture.collect(store, id, report, 1); e.Status != "unavailable" || e.Archive != "" {
		t.Fatalf("unsafe input: %+v", e)
	}
	writeIntakeFile(t, filepath.Join(root, "good.xml"), "<testsuites/>")
	if e := capture.collect(store, id, report, 2); e.Status != "partial" || e.Files != 1 || e.Attempt != 2 {
		t.Fatalf("partial: %+v", e)
	}
}
