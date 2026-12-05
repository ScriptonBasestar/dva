package cirun

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DrainRetained is a work tree path the drain left for the operator, with
// the reason (stop document "retained").
type DrainRetained struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// cleanupItem is one decision of «drain 한 번» 3 for the trees an earlier
// drain left: remove a tree (and its pair file), keep both, or drop a stale
// <h>.claim.tmp.
type cleanupItem struct {
	Hash   string
	Remove bool
	// DropTmp removes <h>.claim.tmp only; it never decides the tree.
	DropTmp bool
	Reason  string
}

// planCleanup reads drain/worktrees and decides every entry without changing
// anything, so --dry-run shows what a real drain would retain. Only
// 16-hex-digit directories and <h>.claim / <h>.claim.tmp files are looked at.
func (d drainDirs) planCleanup() ([]cleanupItem, error) {
	entries, err := os.ReadDir(d.Worktrees)
	if err != nil {
		return nil, err
	}
	hashes := map[string]bool{}
	var items []cleanupItem
	for _, e := range entries {
		name := e.Name()
		switch {
		case drainTreeName.MatchString(name):
			hashes[name] = true
		case strings.HasSuffix(name, pairTmpSuffix) && drainTreeName.MatchString(strings.TrimSuffix(name, pairTmpSuffix)):
			items = append(items, cleanupItem{Hash: strings.TrimSuffix(name, pairTmpSuffix), DropTmp: true})
		case strings.HasSuffix(name, pairSuffix) && drainTreeName.MatchString(strings.TrimSuffix(name, pairSuffix)):
			hashes[strings.TrimSuffix(name, pairSuffix)] = true
		}
	}
	sorted := make([]string, 0, len(hashes))
	for h := range hashes {
		sorted = append(sorted, h)
	}
	sort.Strings(sorted)
	for _, h := range sorted {
		items = append(items, d.planTree(h))
	}
	return items, nil
}

func (d drainDirs) planTree(h string) cleanupItem {
	if info, err := os.Lstat(d.treePath(h)); err == nil && (!info.IsDir() || info.Mode()&fs.ModeSymlink != 0) {
		return cleanupItem{Hash: h, Reason: "not a directory"}
	}
	p, err := d.readPair(h)
	if errors.Is(err, fs.ErrNotExist) {
		// Never registered with git and no process started: direct remove.
		return cleanupItem{Hash: h, Remove: true}
	}
	if err != nil {
		return cleanupItem{Hash: h, Reason: "pair file: " + err.Error()}
	}
	ok, reason := d.removable(p)
	return cleanupItem{Hash: h, Remove: ok, Reason: reason}
}

// applyCleanup carries out a plan and returns the paths that stay. A tree
// planned for removal that cannot be removed stays with the failure as its
// reason.
func (d drainDirs) applyCleanup(ctx context.Context, items []cleanupItem) []DrainRetained {
	var retained []DrainRetained
	for _, it := range items {
		switch {
		case it.DropTmp:
			_ = os.Remove(filepath.Join(d.Worktrees, it.Hash+pairTmpSuffix))
		case it.Remove:
			if reason := d.removeTree(ctx, it.Hash); reason != "" {
				retained = append(retained, DrainRetained{Path: d.treePath(it.Hash), Reason: reason})
			}
		default:
			retained = append(retained, DrainRetained{Path: d.treePath(it.Hash), Reason: it.Reason})
		}
	}
	return retained
}

// plannedRetained is what applyCleanup would retain if every planned removal
// succeeds: the --dry-run view.
func (d drainDirs) plannedRetained(items []cleanupItem) []DrainRetained {
	var retained []DrainRetained
	for _, it := range items {
		if !it.DropTmp && !it.Remove {
			retained = append(retained, DrainRetained{Path: d.treePath(it.Hash), Reason: it.Reason})
		}
	}
	return retained
}
