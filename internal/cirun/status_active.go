package cirun

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Only terminal records are scope independent. Active entries, including
// detached queue executions, use the normal request-root and lock checks.
type terminalIndex struct {
	previous, current map[string]bool
}

func terminalReceipt(r Report) bool {
	if r.ID == "" || !filepath.IsAbs(r.Root) {
		return false
	}
	switch r.Status {
	case "succeeded", "failed", "canceled", "timed_out", "stale", "skipped", "busy":
		return true
	}
	return false
}

func fileIdentity(info os.FileInfo, dev, ino uint64, sec, nsec int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%d:%d:%d:%d:%d:%s", dev, ino, info.Size(), info.ModTime().UnixNano(), sec, nsec, info.Name()))
	return hex.EncodeToString(sum[:])
}

// ActiveForRoots reads the authoritative receipt directory on each call.
// The private, versioned optimization contains no commands or report data.
// Cache loss, corruption and write failures must not prevent an actual scan.
func ActiveForRoots(dir string, roots []string) ([]Report, error) {
	state, err := stateDirectory(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(state, ".terminal-status-v1")
	index := terminalIndex{previous: readTerminalIndex(path), current: make(map[string]bool)}
	result, err := scanStatus(state, roots, nil, &index)
	if err != nil {
		return nil, err
	}
	if !maps.Equal(index.previous, index.current) {
		saveTerminalIndex(path, index.current)
	}
	return result.Reports, nil
}

const maxTerminalIndex = 16 << 20

func readTerminalIndex(path string) map[string]bool {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > maxTerminalIndex {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxTerminalIndex+1))
	if err != nil || len(raw) > maxTerminalIndex {
		return nil
	}
	checksum, body, ok := bytes.Cut(raw, []byte("\n"))
	if !ok || string(checksum) != fmt.Sprintf("%x", sha256.Sum256(body)) {
		return nil
	}
	ids := map[string]bool{}
	for id := range strings.Lines(string(body)) {
		if len(id) != 65 || id[64] != '\n' {
			return nil
		}
		ids[id[:64]] = true
	}
	return ids
}

func saveTerminalIndex(path string, ids map[string]bool) {
	if len(ids) > (maxTerminalIndex-65)/65 {
		return
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	var body bytes.Buffer
	for _, k := range keys {
		body.WriteString(k)
		body.WriteByte('\n')
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".status-index-*")
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = fmt.Fprintf(f, "%x\n", sha256.Sum256(body.Bytes()))
	if err == nil {
		_, err = body.WriteTo(f)
	}
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), path)
	}
}
