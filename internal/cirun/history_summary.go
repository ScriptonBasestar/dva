package cirun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

var errSummaryClose = errors.New("close CI history input")

func closeSummaryRejected(closer io.Closer, cause error) error {
	if err := closer.Close(); err != nil {
		return errors.Join(cause, fmt.Errorf("%w: %w", errSummaryClose, err))
	}
	return cause
}

// HistorySummary is descriptive; this receipt schema cannot prove comparable
// complete command/configuration and cache provenance.
type HistorySummary struct {
	CacheLookups        CacheLookups             `json:"cache_lookups"`
	StepCacheLookups    map[string]*CacheLookups `json:"step_cache_lookups"`
	Timeouts            TimeoutCounts            `json:"timeouts"`
	Verification        VerificationCounts       `json:"verification"`
	Schema              string                   `json:"schema"`
	Root                string                   `json:"root,omitempty"`
	RepositoryLocalID   string                   `json:"repository_local_id,omitempty"`
	Profile             string                   `json:"profile"`
	SelectionCount      int                      `json:"selection_count"`
	RequestRuns         map[string][]string      `json:"request_runs,omitempty"`
	StatusCounts        map[string]int           `json:"status_counts"`
	DispositionCounts   map[string]int           `json:"disposition_counts"`
	ExcludedByReason    map[string]int           `json:"excluded_by_reason"`
	ReadExclusions      map[string]int           `json:"read_exclusions"`
	Conditions          []SummaryCondition       `json:"conditions"`
	Observations        []HistoryObservation     `json:"observations"`
	CurrentLongestSteps []SummaryRun             `json:"current_longest_steps"`
	EligibleSampleCount int                      `json:"eligible_sample_count"`
	Cohorts             []any                    `json:"cohorts"`
	Sparse              bool                     `json:"sparse"`
}

// CacheLookups counts explicit decisions only, including misses whose check failed.
type CacheLookups struct {
	MissReasons map[string]int `json:"miss_reasons,omitempty"`
	Hits        int            `json:"hits"`
	Misses      int            `json:"misses"`
	Bypassed    int            `json:"bypassed"`
	Unknown     int            `json:"unknown"`
	HitRate     *float64       `json:"hit_rate"`
}

func (c *CacheLookups) add(disposition, reason string) {
	switch disposition {
	case "reused":
		c.Hits++
	case "executed":
		c.Misses++
		// Receipt reasons are untrusted. Count only loadReuse's known labels.
		switch reason {
		case "miss", "unreadable cache", "malformed cache", "future cache timestamp", "expired cache", "output mismatch":
		default:
			reason = "unknown"
		}
		if c.MissReasons == nil {
			c.MissReasons = make(map[string]int)
		}
		c.MissReasons[reason]++
	case "bypassed":
		c.Bypassed++
	default:
		c.Unknown++
	}
}

func (c *CacheLookups) finish() {
	if n := c.Hits + c.Misses; n > 0 {
		rate := float64(c.Hits) / float64(n)
		c.HitRate = &rate
	}
}

type SummaryCondition struct {
	RunID                 string   `json:"run_id"`
	Host                  string   `json:"host"`
	OS                    string   `json:"os"`
	Arch                  string   `json:"arch"`
	Profile               string   `json:"profile"`
	ConfigurationShape    string   `json:"configuration_shape"`
	ConfigurationComplete bool     `json:"configuration_complete"`
	CacheCondition        string   `json:"cache_condition"`
	Exclusions            []string `json:"exclusions"`
}

type SummaryRun struct {
	RunID  string        `json:"run_id"`
	Status string        `json:"status"`
	Steps  []HistoryStep `json:"steps"`
}

// ReadHistorySummary retains only the requested selection. The directory is
// shared by all projects and includes logs, locks and other non-receipt files.
func ReadHistorySummary(ctx context.Context, dir, root, repositoryID, profile string) (HistorySummary, error) {
	selector := &summarySelector{root: root, repositoryID: repositoryID, profile: profile}
	reports, excluded, err := readSummaryReceipts(ctx, dir, selector)
	if err != nil {
		return HistorySummary{}, err
	}
	return selector.summarize(reports, time.Now(), excluded), nil
}

type summarySelector struct {
	query                       *HistoryQuery
	root, repositoryID, profile string
	missingRepositoryID         int
}

func (s *summarySelector) matches(r *Report) bool {
	if s == nil {
		return true // Unfiltered receipt reader.
	}
	if q := s.query; q != nil {
		if q.ID != "" {
			return strings.HasPrefix(r.ID, q.ID)
		}
		if r.StartedAt.Before(q.Since) || (q.Status != "" && r.Status != q.Status) {
			return false
		}
	}
	if r.Profile != s.profile {
		return false
	}
	if s.repositoryID == "" {
		return r.Root == s.root
	}
	if r.Observability == nil || r.Observability.RepositoryLocalID == "" {
		s.missingRepositoryID++
		return false
	}
	return r.Observability.RepositoryLocalID == s.repositoryID
}

// ReadSummaryReceipts applies the selection limits to all valid receipts.
func ReadSummaryReceipts(dir string) ([]Report, map[string]int, error) {
	return readSummaryReceipts(context.Background(), dir, nil)
}

func readSummaryReceipts(ctx context.Context, dir string, selector *summarySelector) ([]Report, map[string]int, error) {
	state, err := stateDirectory(dir)
	if err != nil {
		return nil, nil, err
	}
	f, err := openSummaryState(state)
	if os.IsNotExist(err) {
		return nil, map[string]int{}, nil
	}
	if err != nil {
		if errors.Is(err, errSummaryClose) {
			return nil, nil, err
		}
		return nil, map[string]int{"state_directory_unavailable": 1}, nil
	}
	reports, excluded, readErr := readSummaryFromOpenedDir(ctx, f, selector)
	if closeErr := f.Close(); closeErr != nil {
		return nil, nil, errors.Join(readErr, fmt.Errorf("%w: %w", errSummaryClose, closeErr))
	}
	return reports, excluded, readErr
}

type receiptRead struct {
	report      Report
	size        int
	reason      string
	closeFailed bool
}

func readReceiptInto(dir *os.File, name string, buf *bytes.Buffer) receiptRead {
	file, reason, err := openSummaryReceipt(dir, name)
	if err != nil {
		return receiptRead{reason: reason, closeFailed: errors.Is(err, errSummaryClose)}
	}
	buf.Reset()
	_, err = buf.ReadFrom(io.LimitReader(file, (4<<20)+1))
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return receiptRead{reason: "unreadable", closeFailed: closeErr != nil}
	}
	if buf.Len() > 4<<20 {
		return receiptRead{reason: "oversized"}
	}
	var report Report
	if json.Unmarshal(buf.Bytes(), &report) != nil || report.ID != strings.TrimSuffix(name, ".json") {
		return receiptRead{reason: "invalid_receipt"}
	}
	return receiptRead{report: report, size: buf.Len()}
}

// readBatch drains every started read before returning, including on cancellation.
// The caller owns the directory descriptor and reuses the buffers after the join.
func readBatch(ctx context.Context, f *os.File, entries []os.DirEntry, prefix string, buffers []bytes.Buffer, results []receiptRead) ([]os.DirEntry, int) {
	var wg sync.WaitGroup
	n := 0
	for n < len(buffers) && len(entries) > 0 && ctx.Err() == nil {
		name := entries[0].Name()
		entries = entries[1:]
		if !strings.HasSuffix(name, ".json") || !safeID(strings.TrimSuffix(name, ".json")) {
			continue
		}
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		i := n
		n++
		if i == len(buffers)-1 || len(entries) == 0 {
			results[i] = readReceiptInto(f, name, &buffers[i])
		} else {
			wg.Go(func() { results[i] = readReceiptInto(f, name, &buffers[i]) })
		}
	}
	wg.Wait()

	return entries, n
}

func readSummaryFromOpenedDir(ctx context.Context, f *os.File, selector *summarySelector) ([]Report, map[string]int, error) {
	var reports []Report
	excluded := map[string]int{}
	totalBytes := 0
	var recent recentReceipts
	// Limit both open files and decoded reports in flight. Only history
	// queries fan out. Fold results in directory order for selection limits.
	width := 1
	var prefix string
	if selector != nil && selector.query != nil {
		prefix = selector.query.ID
		if prefix == "" {
			width = min(4, runtime.GOMAXPROCS(0))
		}
	}
	buffers := make([]bytes.Buffer, width)
	results := make([]receiptRead, width)
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		entries, err := f.ReadDir(256)
		if err != nil && err != io.EOF {
			return nil, nil, err
		}
		for len(entries) > 0 {
			var n int
			entries, n = readBatch(ctx, f, entries, prefix, buffers, results)
			if e := ctx.Err(); e != nil {
				return nil, nil, e
			}
			for _, item := range results[:n] {
				if item.reason != "" {
					excluded[item.reason]++
					if item.closeFailed {
						excluded["close_failed"]++
					}
					continue
				}
				report := item.report
				if !selector.matches(&report) {
					continue
				}
				if selector != nil && selector.query != nil && selector.query.Limit > 0 && selector.query.Limit <= 10000 {
					totalBytes += recent.retain(report, item.size, selector.query.Limit)
					if totalBytes > 64<<20 {
						return nil, nil, errors.New("CI history selection exceeds 64 MiB")
					}
					continue
				}
				if len(reports) >= 10000 {
					return nil, nil, errors.New("CI history selection exceeds 10000 receipts")
				}
				totalBytes += item.size
				if totalBytes > 64<<20 {
					return nil, nil, errors.New("CI history selection exceeds 64 MiB")
				}
				reports = append(reports, report)
			}
			clear(results[:n])
		}
		if err == io.EOF {
			for _, item := range recent {
				reports = append(reports, item.run)
			}
			return reports, excluded, nil
		}
	}
}

func SummarizeHistory(reports []Report, root, repositoryID, profile string, now time.Time, readExclusions map[string]int) HistorySummary {
	selector := summarySelector{root: root, repositoryID: repositoryID, profile: profile}
	var selected []Report
	for i := range reports {
		if selector.matches(&reports[i]) {
			selected = append(selected, reports[i])
		}
	}
	return selector.summarize(selected, now, readExclusions)
}

func (q *summarySelector) summarize(selected []Report, now time.Time, readExclusions map[string]int) HistorySummary {
	s := HistorySummary{Timeouts: TimeoutCounts{StepAdmission: map[string]int{}, Steps: map[string]int{}}, Schema: "dva-ci-history-summary/1", Root: q.root, RepositoryLocalID: q.repositoryID, Profile: q.profile,
		StepCacheLookups: make(map[string]*CacheLookups),
		StatusCounts:     map[string]int{}, DispositionCounts: map[string]int{"executed": 0, "reused": 0, "unknown": 0},
		ExcludedByReason: map[string]int{}, ReadExclusions: readExclusions, Conditions: []SummaryCondition{},
		CurrentLongestSteps: []SummaryRun{}, Observations: []HistoryObservation{}, Cohorts: []any{}, Sparse: true}
	if s.ReadExclusions == nil {
		s.ReadExclusions = map[string]int{}
	}
	if q.missingRepositoryID > 0 {
		s.ExcludedByReason["repository_id_missing"] = q.missingRepositoryID
	}
	sort.SliceStable(selected, func(i, j int) bool { return selected[i].StartedAt.After(selected[j].StartedAt) })
	remaining := maxHistoryStepObservations
	for _, r := range selected {
		if r.Request != nil && ValidRequestID(r.Request.ID) {
			if s.RequestRuns == nil {
				s.RequestRuns = make(map[string][]string)
			}
			s.RequestRuns[r.Request.ID] = append(s.RequestRuns[r.Request.ID], r.ID)
		}
		s.Observations = append(s.Observations, projectHistoryObservation(r, &remaining))
		s.SelectionCount++
		s.StatusCounts[r.Status]++
		s.Verification.add(r)
		s.Timeouts.add(r)
		c := SummaryCondition{RunID: r.ID, Profile: r.Profile, Host: "unknown", OS: "unknown", Arch: "unknown", ConfigurationShape: "unknown", CacheCondition: "unknown", Exclusions: []string{}}
		if o := r.Observability; o != nil {
			if o.Host != "" {
				c.Host = o.Host
			}
			if o.OS != "" {
				c.OS = o.OS
			}
			if o.Arch != "" {
				c.Arch = o.Arch
			}
			if o.ConfigurationShapeFingerprint != "" {
				c.ConfigurationShape = o.ConfigurationShapeFingerprint
			}
			c.ConfigurationComplete = o.ConfigurationFingerprintComplete
			if o.CacheCondition != "" {
				c.CacheCondition = o.CacheCondition
			}
		}
		if c.Host == "unknown" || c.OS == "unknown" || c.Arch == "unknown" {
			c.Exclusions = append(c.Exclusions, "host_missing")
		}
		if !c.ConfigurationComplete {
			c.Exclusions = append(c.Exclusions, "configuration_incomplete")
		}
		if c.CacheCondition == "unknown" {
			c.Exclusions = append(c.Exclusions, "cache_unknown")
		}
		if r.Status != "succeeded" {
			c.Exclusions = append(c.Exclusions, "not_succeeded")
		}
		if r.StartedAt.IsZero() || r.FinishedAt.IsZero() || r.FinishedAt.Before(r.StartedAt) || r.FinishedAt.After(now) || r.StartedAt.After(now) {
			c.Exclusions = append(c.Exclusions, "invalid_or_future_time")
		}
		// A shape fingerprint does not prove exact command/configuration or cache
		// provenance, even if a producer sets the completeness boolean.
		c.Exclusions = append(c.Exclusions, "complete_provenance_unavailable")
		for _, reason := range c.Exclusions {
			s.ExcludedByReason[reason]++
		}
		for _, step := range r.Steps {
			disposition, reason := "unknown", ""
			if step.Reuse != nil {
				reason = step.Reuse.Reason
				switch step.Reuse.Disposition {
				case "executed", "bypassed", "reused":
					disposition = step.Reuse.Disposition
				}
			}
			s.CacheLookups.add(disposition, reason)
			if s.StepCacheLookups[step.Name] == nil {
				s.StepCacheLookups[step.Name] = &CacheLookups{}
			}
			s.StepCacheLookups[step.Name].add(disposition, reason)
			if disposition == "bypassed" {
				disposition = "executed" // Preserve the original aggregate.
			}
			s.DispositionCounts[disposition]++
		}
		s.Conditions = append(s.Conditions, c)
		analysis := AnalyzeHistory([]Report{r}, r.Root, r.Profile)
		if len(analysis.Runs) > 0 {
			s.CurrentLongestSteps = append(s.CurrentLongestSteps, SummaryRun{RunID: r.ID, Status: r.Status, Steps: analysis.Runs[0].RecordedDurationRanking})
		}
	}
	s.CacheLookups.finish()
	for _, counts := range s.StepCacheLookups {
		counts.finish()
	}
	return s
}
