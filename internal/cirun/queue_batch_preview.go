package cirun

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Recommendations only. Never write the queue, fetch or start a check.
// A normal submission still has to reprove coverage and pass admission.
type batchPreview struct {
	Dir     string   `json:"dir"`
	Head    string   `json:"head"`
	Profile string   `json:"profile"`
	Base    string   `json:"base,omitempty"`
	IDs     []string `json:"covers"`
}

func (s RequestStore) previewIntegrated(parent context.Context, rows []QueueRequestRecord, doc *ConsolidationPreview) {
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	var pending []QueueRequestRecord
	type group struct{ common, rel string }
	counts := map[group]int{}
	for _, r := range rows {
		if r.State != RequestPending || r.QueuePurpose != "optional" || !limitedHeavy(r) || !replayIntent(r) || r.Subproject != "" || doc.Replacements[r.ID] != "" || r.UID != os.Getuid() || filepath.Base(r.CommonDir) != ".git" || !filepath.IsAbs(r.CommonDir) || filepath.Clean(r.CommonDir) != r.CommonDir {
			continue
		}
		pending = append(pending, r)
		counts[group{r.CommonDir, r.RelPath}]++
	}
	seen := map[reviewScope]bool{}
	for _, r := range slices.Backward(pending) {
		if ctx.Err() != nil {
			break
		}
		key := r.exactReviewScope()
		key.top = ""
		if counts[group{r.CommonDir, r.RelPath}] < 2 || seen[key] {
			continue
		}
		seen[key] = true
		target := primaryQueueTarget(ctx, r.CommonDir)
		if target == "" {
			continue
		}
		ref := queueTargetRemote + target
		out, err := requestGitOutput(ctx, "", "--git-dir="+r.CommonDir, "rev-parse", "--verify", ref+"^{commit}")
		if err != nil {
			continue
		}
		dir := filepath.Join(filepath.Dir(r.CommonDir), r.RelPath)
		in := IntakeRequest{Dir: dir, Profile: r.Profile, Head: strings.TrimSpace(out), Base: r.Base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
		next, rejection, err := prepareQueueRequest(ctx, in, nil)
		if err != nil || rejection != nil || next.CommonDir != r.CommonDir || next.RelPath != r.RelPath || !next.targetGroup() || next.SupersedeBranch != ref || !limitedHeavy(next) || !next.needsBoundReceipt() || !successorInputsAvailable(ctx, next) {
			continue
		}
		if slices.ContainsFunc(rows, func(x QueueRequestRecord) bool { return x.Key == next.Key }) {
			continue
		}
		direct, covered, _ := s.proveCapacity(ctx, pending, next)
		var ids []string
		for id := range direct {
			ids = append(ids, id)
		}
		for id := range covered {
			ids = append(ids, id)
		}
		if len(ids) < 2 || ctx.Err() != nil {
			continue
		}
		slices.Sort(ids)
		doc.Integrated = append(doc.Integrated, batchPreview{Dir: dir, Head: next.Head, Base: next.Base, Profile: next.Profile, IDs: ids})
	}
	doc.BatchIncomplete = ctx.Err() != nil
}
