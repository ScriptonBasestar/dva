package cirun

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// QueueJUnitEvidence belongs to the request snapshot, not the diagnostic
// receipt. Neither report contents nor their test names belong in queue logs.
type QueueJUnitEvidence struct {
	Status  string `json:"status"`
	Attempt int    `json:"attempt,omitempty"`
	RunID   string `json:"run_id,omitempty"`
	Archive string `json:"archive,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
	Files   int    `json:"files,omitempty"`
}

const junitLimit = 8 << 20

type junitCapture struct {
	root     string
	initial  os.FileInfo
	paths    []string
	expected int
}

// A committed fixture (even if rewritten by a step) cannot be evidence.
func prepareJUnit(root string, paths []string) *junitCapture {
	if len(paths) == 0 {
		return nil
	}
	c := &junitCapture{root: root, expected: len(paths)}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return c
	}
	defer func() { _ = tree.Close() }()
	c.initial, _ = tree.Stat(".")
	for _, name := range paths {
		if _, err := tree.Lstat(name); errors.Is(err, os.ErrNotExist) {
			c.paths = append(c.paths, name)
		}
	}
	return c
}

func (c *junitCapture) collect(store RequestStore, id string, report Report, attempt int) *QueueJUnitEvidence {
	e := &QueueJUnitEvidence{Status: "unavailable", Attempt: attempt, RunID: report.ID}
	if report.CleanupUncertain || !ValidRequestID(id) || !safeID(report.ID) || c.initial == nil {
		return e
	}
	tree, err := os.OpenRoot(c.root)
	if err != nil {
		return e
	}
	defer func() { _ = tree.Close() }()
	if now, err := tree.Stat("."); err != nil || !os.SameFile(c.initial, now) {
		return e
	}
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	remaining := int64(junitLimit)
	for _, name := range c.paths {
		data := readJUnit(tree, name, remaining)
		if data == nil {
			continue
		}
		remaining -= int64(len(data))
		entry, err := archive.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return e
		}
		if _, err := entry.Write(data); err != nil {
			return e
		}
		e.Files++
	}
	if err := archive.Close(); err != nil || e.Files == 0 {
		return e
	}
	name := id + ".junit.zip"
	if err := store.writePrivate(name, buf.Bytes()); err != nil {
		e.Status = "write_failed"
		e.Files = 0
		return e
	}
	sum := sha256.Sum256(buf.Bytes())
	e.Archive = filepath.Join(store.Dir, name)
	e.SHA256 = hex.EncodeToString(sum[:])
	e.Status = "stored"
	if e.Files != c.expected {
		e.Status = "partial"
	}
	return e
}

func readJUnit(tree *os.Root, name string, limit int64) []byte {
	// Reject even in-tree aliases, including symlinked parent directories.
	for i := range len(name) {
		if name[i] != '/' {
			continue
		}
		if info, err := tree.Lstat(name[:i]); err != nil || !info.IsDir() {
			return nil
		}
	}
	f, err := openJUnit(tree, name)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() <= 0 || stat.Size() > limit {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != stat.Size() || !junitDocument(data) {
		return nil
	}
	return data
}

// Check document framing only. Suite selection, counts and verdicts are the
// project's responsibility. Never include parser diagnostics or XML in logs.
func junitDocument(data []byte) bool {
	d := xml.NewDecoder(bytes.NewReader(data))
	seen := false
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return seen
		}
		if err != nil {
			return false
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if seen || (t.Name.Local != "testsuite" && t.Name.Local != "testsuites") || d.Skip() != nil {
				return false
			}
			seen = true
		case xml.CharData:
			if strings.TrimSpace(string(t)) != "" {
				return false
			}
		case xml.Directive:
			return false
		}
	}
}
