package cirun

import (
	"context"
	"crypto/sha1" // Git blob identity for SHA-1 repositories.
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A slot holds only ordinary checkout contents. Every caller still gets a
// fresh detached HEAD, index, worktree config, hooks policy and claim.
// The drain lock is held through both transfers. No registration is parked.
type checkoutSlot struct {
	times             map[string]time.Time
	ctx               context.Context
	dir, common, head string
	blobs             map[string]string
	dirs              map[string]bool
}

func (s checkoutSlot) matches(name, root string) bool {
	base, err := os.OpenRoot(root)
	if err != nil {
		return false
	}
	defer func() { _ = base.Close() }()
	count := 0
	var paths []string
	err = filepath.WalkDir(filepath.Join(root, name), func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if s.ctx.Err() != nil || !plainCheckoutPath(path) {
			return fs.ErrInvalid
		}
		paths = append(paths, path)
		info, err := e.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(time.Now()) {
			return fs.ErrInvalid
		}
		if s.times != nil {
			if stamp, ok := s.times[rel]; !ok || !info.ModTime().Equal(stamp) {
				return fs.ErrInvalid
			}
		}
		if e.IsDir() {
			if !s.dirs[rel] || info.Mode() != fs.ModeDir|0755 || !fileOwned(info) {
				return fs.ErrInvalid
			}
			return nil
		}
		want, ok := s.blobs[rel]
		if !ok {
			return fs.ErrInvalid
		}
		mode, oid, _ := strings.Cut(want, " ")
		if !checkoutBlob(base, rel, info, mode, oid) {
			return fs.ErrInvalid
		}
		count++
		return nil
	})
	if err != nil {
		return false
	}
	for p := range s.blobs {
		if strings.HasPrefix(p, name+"/") {
			count--
		}
	}
	return count == 0 && plainCheckoutACL(s.ctx, paths)
}

func checkoutBlob(root *os.Root, path string, info fs.FileInfo, mode, oid string) bool {
	h := sha1.New()
	if len(oid) == 64 {
		h = sha256.New()
	}
	switch mode {
	case "120000":
		if info.Mode()&os.ModeSymlink == 0 {
			return false
		}
		target, err := root.Readlink(path)
		if err != nil {
			return false
		}
		_, _ = fmt.Fprintf(h, "blob %d%c%s", len(target), 0, target)
	case "100644", "100755":
		if !info.Mode().IsRegular() || fmt.Sprintf("100%03o", info.Mode()) != mode {
			return false
		}
		f, err := openJUnit(root, path)
		if err != nil {
			return false
		}
		_, _ = fmt.Fprintf(h, "blob %d%c", info.Size(), 0)
		_, err = io.Copy(h, f)
		if f.Close() != nil || err != nil {
			return false
		}
	default:
		return false
	}
	return fmt.Sprintf("%x", h.Sum(nil)) == oid
}

// Refuse transformations that require a real checkout (including LFS),
// submodules and sparse trees. The input is the pinned commit, never a
// previous worker's index. Unsupported repositories take the normal path.
func newCheckoutSlot(ctx context.Context, common, head, dir string) *checkoutSlot {
	git := func(args ...string) (string, error) {
		return requestGitOutput(ctx, "", append([]string{"-c", "core.hooksPath=/dev/null", "--git-dir=" + common}, args...)...)
	}
	links, err := git("config", "--type=bool", "--default=true", "--get", "core.symlinks")
	if err != nil || strings.TrimSpace(links) != "true" {
		return nil
	}
	raw, err := git("ls-tree", "-rz", head)
	if err != nil {
		return nil
	}
	s := &checkoutSlot{ctx: ctx, dir: dir, common: common, head: head, blobs: map[string]string{}, dirs: map[string]bool{}}
	var names strings.Builder
	for entry := range strings.SplitSeq(raw, "\x00") {
		if entry == "" {
			continue
		}
		meta, path, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 3 || fields[1] != "blob" || !filepath.IsLocal(path) || filepath.Clean(path) != path || strings.EqualFold(strings.Split(path, "/")[0], ".git") {
			return nil
		}
		names.WriteString(path)
		names.WriteByte(0)
		s.blobs[path] = fields[0] + " " + fields[2]
		for p := filepath.Dir(path); p != "."; p = filepath.Dir(p) {
			s.dirs[p] = true
		}
	}
	cmd := requestGit(ctx, "", "-c", "core.hooksPath=/dev/null", "--git-dir="+common, "check-attr", "--source="+head, "--stdin", "-z", "filter", "ident", "working-tree-encoding", "eol", "text", "crlf")
	cmd.Stdin = strings.NewReader(names.String())
	attrs, err := cmd.Output()
	if err != nil {
		return nil
	}
	parts := strings.Split(string(attrs), "\x00")
	if len(parts) != 18*len(s.blobs)+1 {
		return nil
	}
	for i := 2; i < len(parts); i += 3 {
		allowed := parts[i] == "unspecified" || parts[i] == "unset" ||
			(parts[i-1] == "eol" && parts[i] == "lf") ||
			(parts[i-1] == "text" && parts[i] == "set" && parts[i-3] == "lf")
		if !allowed {
			return nil
		}
	}
	crlf, err := git("config", "--default=false", "--get", "core.autocrlf")
	if err != nil || (strings.TrimSpace(crlf) != "false" && strings.TrimSpace(crlf) != "input") {
		return nil
	}
	return s
}

// A commit directory names the exact original tree. Before borrowing it,
// check the bytes again without trusting the previous index or stat cache.
// Only unlink obsolete tracked paths inside a verified, disposable subtree.
// Never recurse into an unexpected entry, even when it is ignored by Git.
func (s *checkoutSlot) restore(ctx context.Context, tree string) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || len(id) != len(s.head) || strings.Trim(id, "0123456789abcdef") != "" {
			continue
		}
		from := filepath.Join(s.dir, id)
		if !privateCheckoutDir(from) {
			continue
		}
		old := s
		if id != s.head {
			old = newCheckoutSlot(ctx, s.common, id, s.dir)
		}
		if old == nil {
			continue
		}
		for name := range old.dirs {
			if filepath.Dir(name) != "." || !old.matches(name, from) {
				continue
			}
			if !s.pruneTracked(old, from, name) {
				continue
			}
			if s.dirs[name] {
				dst := filepath.Join(tree, name)
				if _, err := os.Lstat(dst); os.IsNotExist(err) {
					_ = os.Rename(filepath.Join(from, name), dst)
				}
			}
		}
		_ = os.Remove(from) // empty only
	}
}

func (s *checkoutSlot) pruneTracked(old *checkoutSlot, from, name string) bool {
	if old == s {
		return true
	}
	prefix := name + "/"
	for path, blob := range old.blobs {
		if strings.HasPrefix(path, prefix) && s.blobs[path] != blob {
			if err := os.Remove(filepath.Join(from, path)); err != nil {
				return false
			}
		}
	}
	var stale []string
	for path := range old.dirs {
		if (path == name || strings.HasPrefix(path, prefix)) && !s.dirs[path] {
			stale = append(stale, path)
		}
	}
	slices.Sort(stale)
	slices.Reverse(stale)
	for _, path := range stale {
		if err := os.Remove(filepath.Join(from, path)); err != nil {
			return false
		}
	}
	return true
}

func privateCheckoutDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && checkPrivateDir(info) == nil
}

func (s *checkoutSlot) available() bool {
	return s != nil && privateCheckoutDir(s.dir)
}

// Capture timestamps before handing a checkout to any task code. Git
// object IDs alone cannot detect touch-only changes to build inputs.
func (s *checkoutSlot) snapshot(tree string) {
	if s == nil {
		return
	}
	s.times = make(map[string]time.Time, len(s.blobs)+len(s.dirs))
	root, err := os.OpenRoot(tree)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	remember := func(path string) {
		if info, err := root.Lstat(path); err == nil {
			s.times[path] = info.ModTime()
		}
	}
	for path := range s.blobs {
		if s.ctx.Err() != nil {
			return
		}
		remember(path)
	}
	for path := range s.dirs {
		if s.ctx.Err() != nil {
			return
		}
		remember(path)
	}
}

func (s *checkoutSlot) park(tree string) {
	if s == nil || s.times == nil {
		return
	}
	dst := filepath.Join(s.dir, s.head)
	for _, path := range []string{s.dir, dst} {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return
		}
		if !privateCheckoutDir(path) {
			return
		}
	}
	for name := range s.dirs {
		if filepath.Dir(name) != "." || !s.matches(name, tree) {
			continue
		}
		path := filepath.Join(dst, name)
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			_ = os.Rename(filepath.Join(tree, name), path)
		}
	}
}

// Begin with a fresh index and ask Git to materialize only missing paths.
// git ls-files -d includes deleted symlinks. No paths are shell-expanded.
func (s *checkoutSlot) populate(ctx context.Context, tree string) error {
	if _, err := requestGitOutput(ctx, tree, "-c", "core.hooksPath=/dev/null", "read-tree", "HEAD"); err != nil {
		return err
	}
	s.restore(ctx, tree)
	missing, err := requestGitOutput(ctx, tree, "-c", "core.hooksPath=/dev/null", "ls-files", "-d", "-z")
	if err != nil {
		return err
	}
	cmd := requestGit(ctx, tree, "-c", "core.hooksPath=/dev/null", "checkout-index", "-z", "--stdin")
	cmd.Stdin = strings.NewReader(missing)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("materialize detached checkout: %w: %s", err, out)
	}
	_, err = requestGitOutput(ctx, tree, "-c", "core.hooksPath=/dev/null", "update-index", "--refresh")
	return err
}

func (d drainDirs) slot(ctx context.Context, rec QueueRequestRecord) *checkoutSlot {
	return newCheckoutSlot(ctx, rec.CommonDir, rec.Head, filepath.Join(filepath.Dir(d.Worktrees), "checkout-"+drainTreeHash(rec.CommonDir)))
}

func (d drainDirs) checkout(ctx context.Context, rec QueueRequestRecord, tree string, nested bool) error {
	if !nested && !rec.Fresh {
		slot := d.slot(ctx, rec)
		if slot.available() {
			if sparse, err := sparseCheckout(ctx, rec.CommonDir); err == nil && !sparse {
				if err := drainGit(ctx, "-c", "core.hooksPath=/dev/null", "--git-dir="+rec.CommonDir, "worktree", "add", "--force", "--force", "--detach", "--no-checkout", tree, rec.Head); err != nil {
					return err
				}
				return slot.populate(ctx, tree)
			}
		}
	}
	return addTree(ctx, rec.CommonDir, tree, rec.Head)
}

func (d drainDirs) recycle(h string, rec QueueRequestRecord, claim string, slot *checkoutSlot) {
	p, err := d.readPair(h)
	if err != nil || p.Nested || p.CommonDir != rec.CommonDir || p.RequestID != rec.ID || p.ClaimID != claim || claim == "" || rec.Fresh {
		return
	}
	if ok, _ := d.removable(p); !ok {
		return
	}
	tree := d.treePath(h)
	if info, err := os.Lstat(tree); err != nil || !info.IsDir() {
		return
	}
	slot.park(tree)
}
