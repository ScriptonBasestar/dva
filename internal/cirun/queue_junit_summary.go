package cirun

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// JUnitSummary reports observed test cases, never the receipt verdict.
// Reports follow the declared order. No names, paths or output are relayed.
type JUnitSummary struct {
	Status  string        `json:"status"`
	Totals  *JUnitCounts  `json:"totals,omitempty"`
	Reports []JUnitCounts `json:"reports,omitempty"`
}

type JUnitCounts struct {
	Tests    int `json:"tests"`
	Failures int `json:"failures"`
	Errors   int `json:"errors"`
	Skipped  int `json:"skipped"`
}

func (c *JUnitCounts) add(other JUnitCounts) {
	c.Tests += other.Tests
	c.Failures += other.Failures
	c.Errors += other.Errors
	c.Skipped += other.Skipped
}

// Only open the request's own sidecar. The bound digest makes it safe to
// parse after releasing the store lock; concurrent expiry yields no evidence.
func (s RequestStore) summarizeJUnit(result QueueResult, e *QueueJUnitEvidence) *JUnitSummary {
	if e == nil {
		return nil
	}
	unavailable := &JUnitSummary{Status: "unavailable"}
	invalid := &JUnitSummary{Status: "invalid"}
	if e.Attempt != result.Attempt || e.RunID != result.AttemptID {
		return invalid
	}
	if e.Status == "partial" {
		return &JUnitSummary{Status: "partial"}
	}
	if e.Status != "stored" {
		return unavailable
	}
	path := filepath.Join(s.Dir, result.RequestID+".junit.zip")
	if e.Archive != path || e.Files < 1 || e.Files > 32 {
		return invalid
	}
	f, err := openPrivateFile(path, os.O_RDONLY)
	if err != nil {
		return unavailable
	}
	// 32 stored entries, each with two copies of a <=512 byte name and
	// fixed-size ZIP headers. Never decompress arbitrary archive methods.
	const maxArchive = junitLimit + (64 << 10)
	data, err := io.ReadAll(io.LimitReader(f, maxArchive+1))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return unavailable
	}
	digest := sha256.Sum256(data)
	if len(data) > maxArchive || hex.EncodeToString(digest[:]) != e.SHA256 {
		return invalid
	}
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(r.File) != e.Files {
		return invalid
	}
	summary := &JUnitSummary{Status: "clean", Totals: &JUnitCounts{}}
	seen := make(map[string]bool)
	remaining := int64(junitLimit)
	for _, entry := range r.File {
		if !fs.ValidPath(entry.Name) || strings.Contains(entry.Name, "\\") || !strings.HasSuffix(entry.Name, ".xml") ||
			!entry.Mode().IsRegular() || entry.Method != zip.Store || seen[entry.Name] || entry.UncompressedSize64 > uint64(remaining) {
			return invalid
		}
		seen[entry.Name] = true
		reader, err := entry.Open()
		if err != nil {
			return invalid
		}
		raw, err := io.ReadAll(io.LimitReader(reader, remaining+1))
		closeErr := reader.Close()
		if err != nil || closeErr != nil || int64(len(raw)) > remaining {
			return invalid
		}
		remaining -= int64(len(raw))
		counts, ok := countJUnit(raw)
		if !ok {
			return invalid
		}
		summary.Reports = append(summary.Reports, counts)
		summary.Totals.add(counts)
		if counts.Tests == 0 || counts.Skipped != 0 {
			summary.Status = "incomplete"
		}
	}
	if summary.Totals.Failures+summary.Totals.Errors > 0 {
		summary.Status = "failed"
	}
	return summary
}

// Match actual testcase outcomes against any published counters, including
// aggregate suite counters. A parent never contributes its totals twice.
func countJUnit(raw []byte) (JUnitCounts, bool) {
	var totals JUnitCounts
	var root bool
	d := xml.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := d.Token()
		if err == io.EOF {
			return totals, root
		}
		if err != nil {
			return JUnitCounts{}, false
		}
		switch t := token.(type) {
		case xml.StartElement:
			if root || (t.Name.Local != "testsuite" && t.Name.Local != "testsuites") {
				return JUnitCounts{}, false
			}
			totals, root = readJUnitSuite(d, t, 1)
			if !root {
				return JUnitCounts{}, false
			}
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return JUnitCounts{}, false
			}
		case xml.Directive:
			return JUnitCounts{}, false
		}
	}
}

func readJUnitSuite(d *xml.Decoder, start xml.StartElement, depth int) (JUnitCounts, bool) {
	var counts JUnitCounts
	if depth > 64 {
		return counts, false
	}
	for {
		token, err := d.Token()
		if err != nil {
			return counts, false
		}
		switch t := token.(type) {
		case xml.EndElement:
			return counts, counts.matches(start.Attr)
		case xml.StartElement:
			switch t.Name.Local {
			case "testsuite":
				child, ok := readJUnitSuite(d, t, depth+1)
				if !ok {
					return counts, false
				}
				counts.add(child)
			case "testcase":
				if start.Name.Local != "testsuite" || !counts.readCase(d, t) {
					return counts, false
				}
			case "properties", "system-out", "system-err":
				if d.Skip() != nil {
					return counts, false
				}
			default:
				return counts, false
			}
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return counts, false
			}
		case xml.Directive:
			return counts, false
		}
	}
}

func (c JUnitCounts) matches(attrs []xml.Attr) bool {
	expected := map[string]int{"tests": c.Tests, "failures": c.Failures, "errors": c.Errors, "skipped": c.Skipped}
	for _, a := range attrs {
		n, ok := expected[a.Name.Local]
		if !ok {
			continue
		}
		v, err := strconv.Atoi(a.Value)
		if err != nil || n != v {
			return false
		}
		expected[a.Name.Local] = -1 // reject duplicate declarations
	}
	return true
}

func (c *JUnitCounts) readCase(d *xml.Decoder, start xml.StartElement) bool {
	named := false
	for _, a := range start.Attr {
		switch a.Name.Local {
		case "name":
			named = strings.TrimSpace(a.Value) != ""
		case "status":
			if a.Value != "run" && a.Value != "passed" && a.Value != "success" {
				return false
			}
		}
	}
	if !named {
		return false
	}
	c.Tests++
	outcome := false
	for {
		token, err := d.Token()
		if err != nil {
			return false
		}
		switch t := token.(type) {
		case xml.EndElement:
			return true
		case xml.StartElement:
			switch t.Name.Local {
			case "system-out", "system-err", "properties":
			case "failure", "error", "skipped":
				if outcome {
					return false
				}
				outcome = true
				switch t.Name.Local {
				case "failure":
					c.Failures++
				case "error":
					c.Errors++
				case "skipped":
					c.Skipped++
				}
			default:
				return false
			}
			if d.Skip() != nil {
				return false
			}
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return false
			}
		case xml.Directive:
			return false
		}
	}
}
