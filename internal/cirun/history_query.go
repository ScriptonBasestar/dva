package cirun

import (
	"container/heap"
	"context"
	"fmt"
	"regexp"
	"sort"
	"time"
)

// HistoryQuery applies filters before the bounded summary reader retains a receipt.
type HistoryQuery struct {
	Root, RepositoryID, Profile, Status, ID string
	Since                                   time.Time
	Limit                                   int
}

type HistorySelection struct {
	Runs     []Report
	Excluded map[string]int
	selector summarySelector
}

func (s HistorySelection) Unassigned() int { return s.selector.missingRepositoryID }

func (s HistorySelection) Summary(now time.Time) HistorySummary {
	return s.selector.summarize(s.Runs, now, s.Excluded)
}

func (q HistoryQuery) Read(ctx context.Context, dir string) (HistorySelection, error) {
	sel := summarySelector{root: q.Root, repositoryID: q.RepositoryID, profile: q.Profile, query: &q}
	r, excluded, err := readSummaryReceipts(ctx, dir, &sel)
	if err != nil {
		return HistorySelection{}, err
	}
	if excluded["state_directory_unavailable"] != 0 {
		return HistorySelection{}, fmt.Errorf("CI receipt directory unavailable")
	}
	return HistorySelection{q.Filter(r), excluded, sel}, nil
}

func (q HistoryQuery) Filter(r []Report) []Report {
	sel := summarySelector{root: q.Root, repositoryID: q.RepositoryID, profile: q.Profile, query: &q}
	result := make([]Report, 0)
	for i := range r {
		if sel.matches(&r[i]) {
			result = append(result, r[i])
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].StartedAt.Equal(result[j].StartedAt) {
			return result[i].ID < result[j].ID
		}
		return result[i].StartedAt.After(result[j].StartedAt)
	})
	if q.Limit > 0 && len(result) > q.Limit {
		result = result[:q.Limit]
	}
	return result
}

var runPrefix = regexp.MustCompile("^[0-9a-f]{8,32}$")

func ReadRun(ctx context.Context, dir, id string) (Report, error) {
	if !runPrefix.MatchString(id) {
		return Report{}, fmt.Errorf("expected 8 to 32 lowercase hexadecimal run ID characters")
	}
	s, err := (HistoryQuery{ID: id}).Read(ctx, dir)
	if err != nil {
		return Report{}, err
	}
	if len(s.Excluded) > 0 {
		return Report{}, fmt.Errorf("cannot resolve %s: unreadable or invalid matching receipt", id)
	}
	if len(s.Runs) == 0 {
		return Report{}, fmt.Errorf("no run matches %s", id)
	}
	if len(s.Runs) != 1 {
		return Report{}, fmt.Errorf("ambiguous run ID %s, supply more characters", id)
	}
	return s.Runs[0], nil
}

// Keep the oldest selected run at the root, replacing it only with a newer
// candidate. Receipt directory order is unspecified.
type recentReceipt struct {
	run   Report
	bytes int
}
type recentReceipts []recentReceipt

func (x recentReceipts) Len() int { return len(x) }
func (x recentReceipts) Less(i, j int) bool {
	a, b := x[i].run, x[j].run
	if a.StartedAt.Equal(b.StartedAt) {
		return a.ID > b.ID
	}
	return a.StartedAt.Before(b.StartedAt)
}
func (x recentReceipts) Swap(i, j int) { x[i], x[j] = x[j], x[i] }
func (x *recentReceipts) Push(v any)   { *x = append(*x, v.(recentReceipt)) }
func (x *recentReceipts) Pop() any {
	i := len(*x) - 1
	v := (*x)[i]
	(*x)[i] = recentReceipt{}
	*x = (*x)[:i]
	return v
}
func (x *recentReceipts) retain(r Report, size, limit int) int {
	heap.Push(x, recentReceipt{r, size})
	if x.Len() > limit {
		return size - heap.Pop(x).(recentReceipt).bytes
	}
	return size
}
