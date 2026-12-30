package cirun

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Cargo still owns freshness. Keep one private target slot per clone and
// never introduce a symlink or redirect a project's configured output path.
type cargoRetrySlot struct{ dir, key, tree string }

func (d drainDirs) cargoSlot(h string, r QueueRequestRecord, o Options, claim string) *cargoRetrySlot {
	if o.Request == nil || o.Request.RetryKey == "" || o.Fresh || r.Fresh || o.Root != d.treePath(h) ||
		environmentValue(o.Env, "CARGO_TARGET_DIR") != "" || !regularCargoFile(filepath.Join(o.Root, "Cargo.toml")) {
		return nil
	}
	pair, err := d.readPair(h)
	if err != nil || pair.Nested || pair.CommonDir != r.CommonDir || pair.RequestID != r.ID || pair.ClaimID != claim || claim == "" {
		return nil
	}
	return d.retrySlot(h, r.ID, o.Request.RetryKey)
}

func (d drainDirs) retrySlot(h, id, key string) *cargoRetrySlot {
	return &cargoRetrySlot{filepath.Join(filepath.Dir(d.Worktrees), "cargo-"+h), id + "." + fmt.Sprintf("%x", sha256.Sum256([]byte(key))), d.treePath(h)}
}

func regularCargoFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && fileOwned(info)
}

func cargoArtifacts(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !fileOwned(info) || info.Mode().Perm()&0022 != 0 {
		return false
	}
	tag := filepath.Join(path, "CACHEDIR.TAG")
	if !regularCargoFile(tag) {
		return false
	}
	f, err := os.Open(tag)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	const signature = "Signature: 8a477f597d28d172789f06886806bc55"
	buf := make([]byte, len(signature))
	_, err = io.ReadFull(f, buf)
	return err == nil && string(buf) == signature
}

func (s cargoRetrySlot) restore() bool {
	src := filepath.Join(s.dir, s.key)
	dst := filepath.Join(s.tree, "target")
	if _, err := os.Lstat(dst); !os.IsNotExist(err) || !privateCheckoutDir(s.dir) || !cargoArtifacts(src) {
		return false
	}
	if err := os.Rename(src, dst); err != nil {
		return false
	}
	_ = os.Remove(s.dir)
	return true
}

var cargoEntry = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Only reclaim a single recognized Cargo cache below the owner's private
// drain directory. Never follow a link or collect arbitrary neighbor files.
func (s cargoRetrySlot) discard() {
	id, sum, _ := strings.Cut(s.key, ".")
	if !ValidRequestID(id) || !cargoEntry.MatchString(sum) || !privateCheckoutDir(s.dir) {
		return
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != s.key || !cargoArtifacts(filepath.Join(s.dir, s.key)) {
		return
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	if root.RemoveAll(s.key) == nil {
		_ = os.Remove(s.dir)
	}
}

func (d *drainer) dropRetryCache(r QueueRequestRecord, prior Report) {
	if req := prior.Request; req != nil && req.ID == r.ID && req.RetryKey != "" {
		d.dirs.retrySlot(drainTreeHash(r.CommonDir), r.ID, req.RetryKey).discard()
	}
}

// Invoked under the drain lock after recovery and after parking. Never
// retain a slot for a terminal request or let it hold up its own retry.
func (d *drainer) sweepCargoSlots() {
	entries, err := os.ReadDir(d.paths.Drain)
	if err != nil {
		return
	}
	for _, e := range entries {
		h, ok := strings.CutPrefix(e.Name(), "cargo-")
		if !ok || !drainTreeName.MatchString(h) {
			continue
		}
		dir := filepath.Join(d.paths.Drain, e.Name())
		if !privateCheckoutDir(dir) {
			continue
		}
		contents, err := os.ReadDir(dir)
		if err != nil || len(contents) != 1 {
			continue
		}
		name := contents[0].Name()
		id, sum, _ := strings.Cut(name, ".")
		if !ValidRequestID(id) || !cargoEntry.MatchString(sum) {
			continue
		}
		slot := cargoRetrySlot{dir, name, d.dirs.treePath(h)}
		r, err := d.paths.Store.Get(id)
		if err != nil && !errors.Is(err, ErrUnknownRequest) {
			continue
		}
		if err != nil || !r.Live() {
			slot.discard()
			continue
		}
		if r.State != RequestPending {
			continue
		}
		prev, err := readResultReceipt(d.receipts, r.Receipt)
		req := prev.Request
		if !interruptedAttempt(r) || err != nil || !cleanRetryInput(prev) || prev.Attestation.After != prev.Attestation.Before ||
			req.ID != id || req.Attempt != r.Attempts || req.Head != r.Head || req.Base != r.Base ||
			drainTreeHash(r.CommonDir) != h || d.dirs.retrySlot(h, id, req.RetryKey).key != name || queueNow().Sub(r.RetryQueuedAt) > 24*time.Hour {
			slot.discard()
			continue
		}
		if free, err := queueSpace(d.dirs.Worktrees); err == nil && free < retrySpace(r, prev, true) {
			slot.discard()
		}
	}
}

func provisionalCargo(report Report, restored bool) bool {
	if !stepStarted(report) {
		return restored
	}
	return !drainRunSettled(report) || report.Status == "timed_out"
}

func (s cargoRetrySlot) park(d drainDirs, h string, r QueueRequestRecord) {
	p, err := d.readPair(h)
	if err != nil || p.Nested || p.CommonDir != r.CommonDir || p.RequestID != r.ID || p.ClaimID != r.LeaseClaim || r.LeaseClaim == "" {
		return
	}
	if ok, _ := d.removable(p); !ok {
		return
	}
	s.save()
}

func (s cargoRetrySlot) save() bool {
	tree, err := os.Lstat(s.tree)
	if err != nil || !tree.IsDir() || !fileOwned(tree) {
		return false
	}
	src := filepath.Join(s.tree, "target")
	if !cargoArtifacts(src) || os.Mkdir(s.dir, 0700) != nil {
		return false
	}
	// Leave volatile incremental state in the disposable checkout. A
	// cancelled compiler can leave a large unfinished incremental graph.
	for _, profile := range []string{"debug", "release"} {
		parent := filepath.Join(src, profile)
		if fi, err := os.Lstat(parent); err == nil && fi.IsDir() {
			if drop, err := os.MkdirTemp(s.tree, ".dva-incremental-"); err == nil {
				_ = os.Rename(filepath.Join(parent, "incremental"), filepath.Join(drop, "incremental"))
			}
		}
	}
	if err := os.Rename(src, filepath.Join(s.dir, s.key)); err != nil {
		_ = os.Remove(s.dir)
		return false
	}
	return true
}
