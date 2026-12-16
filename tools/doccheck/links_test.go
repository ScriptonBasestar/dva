package main

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	bundledSkills "github.com/ScriptonBasestar/dva/skills"
)

func readEmbeddedSkillFiles() (map[string]string, error) {
	files := make(map[string]string)
	for _, name := range bundledSkills.Names {
		err := fs.WalkDir(bundledSkills.Files, name, func(filePath string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			content, err := bundledSkills.Files.ReadFile(filePath)
			if err != nil {
				return err
			}
			files[filePath] = string(content)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// Given a valid relative link target in inventory, When links are checked, Then OK.
func TestLinks_acceptsValidRelativeTarget(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	b := "docs/b.md"
	writeFile(t, root, a, "# A\n\nSee [b](b.md).\n")
	writeFile(t, root, b, "# B\n")
	inv := mustInventory(t, root, a, b)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected OK, errors=%v broken=%v", res.Errors, res.BrokenLinks)
	}
	if res.LinksChecked < 1 {
		t.Fatal("expected at least one link checked")
	}
	if res.BrokenLinks != 0 {
		t.Fatalf("broken_links=%d want 0", res.BrokenLinks)
	}
}

// Given a missing relative target, When links are checked, Then broken.
func TestLinks_failsWhenTargetMissing(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	writeFile(t, root, a, "# A\n\nSee [missing](nope.md).\n")
	inv := mustInventory(t, root, a)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected failure for missing target")
	}
	if res.BrokenLinks != 1 {
		t.Fatalf("broken_links=%d want 1", res.BrokenLinks)
	}
}

// Given a broken relative link outside docs/workflows (e.g. tasks/), When
// Check runs, Then it is detected — link scan is repository-wide (TASK-090).
func TestLinks_detectsBrokenOutsideDocsWorkflows(t *testing.T) {
	root := t.TempDir()
	task := "tasks/todo/sample.md"
	writeFile(t, root, task, "# Sample\n\nSee [gone](../nope-missing.md).\n")
	docs := "docs/ok.md"
	writeFile(t, root, docs, "# Ok\n\n[self](ok.md).\n")
	inv := mustInventory(t, root, task, docs)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected broken link outside docs/workflows to fail the gate")
	}
	if res.BrokenLinks < 1 {
		t.Fatalf("broken_links=%d want >=1; detail=%v", res.BrokenLinks, res.BrokenDetail)
	}
	found := false
	for _, d := range res.BrokenDetail {
		if strings.Contains(d, task) || strings.Contains(d, "nope-missing") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected broken detail for %s, got %v", task, res.BrokenDetail)
	}
	if res.MarkdownChecked != res.MarkdownCandidates-res.SymlinksSkipped {
		t.Fatalf("markdown_checked=%d want candidates-symlinks=%d",
			res.MarkdownChecked, res.MarkdownCandidates-res.SymlinksSkipped)
	}
}

// Given a link to a missing heading anchor, When links are checked, Then broken.
func TestLinks_failsWhenAnchorMissing(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	b := "docs/b.md"
	writeFile(t, root, a, "# A\n\nSee [b](b.md#no-such-heading).\n")
	writeFile(t, root, b, "# B\n\n## Real Heading\n")
	inv := mustInventory(t, root, a, b)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected failure for missing anchor")
	}
	if res.BrokenLinks != 1 {
		t.Fatalf("broken_links=%d want 1", res.BrokenLinks)
	}
}

// Given a link to an existing heading anchor, When links are checked, Then OK.
func TestLinks_acceptsValidAnchor(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	b := "docs/b.md"
	writeFile(t, root, a, "# A\n\nSee [b](b.md#real-heading).\n")
	writeFile(t, root, b, "# B\n\n## Real Heading\n")
	inv := mustInventory(t, root, a, b)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected OK, errors=%v broken=%v", res.Errors, res.BrokenLinks)
	}
	if res.BrokenLinks != 0 {
		t.Fatalf("broken_links=%d want 0", res.BrokenLinks)
	}
}

// Given a broken-looking path only inside fenced or inline code, When links
// are checked, Then it is not reported broken.
func TestLinks_suppressesCodeFencedAndInline(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	content := "# A\n\n" +
		"Inline `](missing.md)` noise.\n\n" +
		"```\n" +
		"[fake](also-missing.md)\n" +
		"```\n\n" +
		"Real [ok](a.md).\n"
	writeFile(t, root, a, content)
	inv := mustInventory(t, root, a)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected OK (code suppressed), errors=%v broken=%v detail=%v",
			res.Errors, res.BrokenLinks, res.BrokenDetail)
	}
	if res.BrokenLinks != 0 {
		t.Fatalf("broken_links=%d want 0", res.BrokenLinks)
	}
	if res.LinksChecked < 1 {
		t.Fatal("expected the real link to be checked")
	}
}

// Given same-file anchor only, When checked, Then resolves against own headings.
func TestLinks_sameFileAnchor(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	writeFile(t, root, a, "# Top\n\n## Section One\n\nJump [here](#section-one).\n")
	inv := mustInventory(t, root, a)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected OK, errors=%v broken=%v", res.Errors, res.BrokenLinks)
	}
}

// Given external and mailto links, When checked, Then they are ignored.
func TestLinks_ignoresExternalAndMailto(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	writeFile(t, root, a, "# A\n\n[web](https://example.com) [mail](mailto:a@b.c) [ok](a.md).\n")
	inv := mustInventory(t, root, a)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected OK, errors=%v broken=%v", res.Errors, res.BrokenLinks)
	}
	if res.LinksChecked != 1 {
		t.Fatalf("links_checked=%d want 1 (only relative)", res.LinksChecked)
	}
}

func TestSkillBundleLinksResolveAndMatchEmbeddedFiles(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := LoadInventory(root)
	if err != nil {
		t.Fatal(err)
	}
	source, err := targetSkillFiles(root, inventory)
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := readEmbeddedSkillFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(source) == 0 || len(source) != len(embedded) {
		t.Fatalf("source skill inventory has %d files, embedded bundle has %d", len(source), len(embedded))
	}
	for path, contents := range source {
		if got, ok := embedded[path]; !ok || got != contents {
			t.Errorf("embedded skill file %s differs from source", path)
		}
	}
	checked, broken := checkSkillBundleLinks(source)
	if checked == 0 {
		t.Fatal("skill bundle link check was vacuous")
	}
	if len(broken) != 0 {
		t.Fatalf("skill links do not resolve in the installed bundle: %v", broken)
	}
}

func TestTargetSkillLinkCheckSkipsRootsWithoutBundledSkills(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "README.md", "# Fixture\n")
	inventory := mustInventory(t, root, "README.md")
	checked, broken, err := checkTargetSkillLinks(root, inventory)
	if err != nil {
		t.Fatal(err)
	}
	if checked != 0 || len(broken) != 0 {
		t.Fatalf("skill link check = (%d, %v), want an empty check for a root without bundled skills", checked, broken)
	}
}

func TestEmbeddedSkillLinkCheckRejectsCheckoutEscapes(t *testing.T) {
	files := map[string]string{
		"dva-ci/references/execution.md": "See [device admission](../../../docs/ci-device.md).\n",
	}
	checked, broken := checkSkillBundleLinks(files)
	if checked != 1 || len(broken) != 1 || !strings.Contains(broken[0], "escapes repository") {
		t.Fatalf("embedded link check = (%d, %v), want one rejected escaping link", checked, broken)
	}
}

func TestEmbeddedSkillLinkCheckAcceptsShippedSiblingAndCanonicalLinks(t *testing.T) {
	files := map[string]string{
		"dva-ci/SKILL.md":                "See [execution](references/execution.md#budget) and [budget](https://github.com/ScriptonBasestar/dva/blob/master/docs/ci-budget.md).\n",
		"dva-ci/references/execution.md": "## Budget\n",
	}
	checked, broken := checkSkillBundleLinks(files)
	if checked != 1 || len(broken) != 0 {
		t.Fatalf("embedded link check = (%d, %v), want one shipped relative link and no errors", checked, broken)
	}
}

// Given the only matching heading is inside a fenced block, When a link
// targets that anchor, Then the link is broken (fenced headings are not anchors).
func TestLinks_failsWhenAnchorOnlyInsideFence(t *testing.T) {
	root := t.TempDir()
	a := "docs/a.md"
	body := "# Top\n\n" +
		"```\n" +
		"## Secret Heading\n" +
		"```\n\n" +
		"Jump [here](#secret-heading).\n"
	writeFile(t, root, a, body)
	inv := mustInventory(t, root, a)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected failure: fenced heading must not create an anchor")
	}
	if res.BrokenLinks != 1 {
		t.Fatalf("broken_links=%d want 1 detail=%v", res.BrokenLinks, res.BrokenDetail)
	}
}

// Given a task link whose target moved to another state directory, When links are checked, Then
// it resolves to the file's actual location — a task's identity is its number, its directory is
// its (changeable) state (TASK-143).
func TestLinks_resolvesMovedTaskLink(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/todo/113-old.md"
	moved := "tasks/done/153-app-up.md"
	writeFile(t, root, referrer, "---\nid: TASK-113\nstatus: todo\n---\n\n# 113\n\nSee [153](../todo/153-app-up.md).\n")
	writeFile(t, root, moved, "---\nid: TASK-153\nstatus: done\n---\n\n# 153\n")
	inv := mustInventory(t, root, referrer, moved)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected the moved task link to resolve; errors=%v detail=%v", res.Errors, res.BrokenDetail)
	}
	if res.StaleLinkPaths != 1 || res.StaleLinkPathsDocs != 0 || res.StaleLinkPathsArchive != 0 {
		t.Fatalf("stale links total/docs/archive=%d/%d/%d want 1/0/0; detail=%v", res.StaleLinkPaths, res.StaleLinkPathsDocs, res.StaleLinkPathsArchive, res.StaleLinkPathDetail)
	}
	if !containsAny(res.StaleLinkPathDetail, "tasks/todo/153-app-up.md", "tasks/done/153-app-up.md") {
		t.Fatalf("expected written and resolved paths in stale detail, got %v", res.StaleLinkPathDetail)
	}
}

// Given a task link written by a card that itself sits under the archive zone, When links are
// checked, Then the stale path is counted in StaleLinkPathsArchive instead of the human-facing
// detail list — that population is closed history a fold cannot avoid re-staling in bulk, and
// the detail list exists to show what to fix (ISSUE-036).
func TestLinks_suppressesStaleWrittenTaskPathFromArchivedCard(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/archive/2026-09/113-old.md"
	moved := "tasks/done/153-app-up.md"
	writeFile(t, root, referrer, "---\nid: TASK-113\nstatus: done\n---\n\n# 113\n\nSee [153](../../todo/153-app-up.md).\n")
	writeFile(t, root, moved, "---\nid: TASK-153\nstatus: done\n---\n\n# 153\n")
	inv := mustInventory(t, root, referrer, moved)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected the moved task link to resolve; errors=%v detail=%v", res.Errors, res.BrokenDetail)
	}
	if res.StaleLinkPaths != 1 || res.StaleLinkPathsDocs != 0 || res.StaleLinkPathsArchive != 1 {
		t.Fatalf("stale links total/docs/archive=%d/%d/%d want 1/0/1; detail=%v", res.StaleLinkPaths, res.StaleLinkPathsDocs, res.StaleLinkPathsArchive, res.StaleLinkPathDetail)
	}
	if len(res.StaleLinkPathDetail) != 0 {
		t.Fatalf("archive-sourced stale path must not appear in the detail list, got %v", res.StaleLinkPathDetail)
	}
}

// Given a live document whose task-card link resolves by id after the literal state directory
// moved, When links are checked, Then it is reported separately from broken links without
// failing the gate (TASK-338).
func TestLinks_reportsStaleWrittenTaskPathFromDocsWithoutFailing(t *testing.T) {
	root := t.TempDir()
	referrer := "docs/guide.md"
	moved := "tasks/archive/done/153-app-up.md"
	writeFile(t, root, referrer, "# Guide\n\nSee [153](../tasks/todo/153-app-up.md).\n")
	writeFile(t, root, moved, "---\nid: TASK-153\nstatus: done\n---\n\n# 153\n")
	inv := mustInventory(t, root, referrer, moved)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("stale written path must not fail the gate; errors=%v broken=%v", res.Errors, res.BrokenDetail)
	}
	if res.BrokenLinks != 0 {
		t.Fatalf("broken_links=%d want 0", res.BrokenLinks)
	}
	if res.StaleLinkPaths != 1 || res.StaleLinkPathsDocs != 1 {
		t.Fatalf("stale links total/docs=%d/%d want 1/1; detail=%v", res.StaleLinkPaths, res.StaleLinkPathsDocs, res.StaleLinkPathDetail)
	}
}

// Given a symlink alias whose apparent relative task link would be stale, When links are
// checked, Then the alias is skipped instead of being counted from its alias location.
func TestLinks_skipsSymlinkAliasForStaleWrittenTaskPath(t *testing.T) {
	root := t.TempDir()
	canonical := "docs/canonical.md"
	alias := "docs/alias.md"
	moved := "tasks/done/153-app-up.md"
	writeFile(t, root, canonical, "# Canonical\n\n[self](canonical.md)\n")
	writeFile(t, root, alias, "# Alias\n\nSee [153](../tasks/todo/153-app-up.md).\n")
	writeFile(t, root, moved, "---\nid: TASK-153\nstatus: done\n---\n\n# 153\n")
	inv := []InventoryEntry{
		{Path: canonical, Mode: modeRegular},
		{Path: alias, Mode: modeSymlink},
		{Path: moved, Mode: modeRegular},
	}

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected symlink alias to be skipped; errors=%v", res.Errors)
	}
	if res.StaleLinkPaths != 0 || res.StaleLinkPathsDocs != 0 {
		t.Fatalf("symlink alias must not add stale paths, got %d/%d", res.StaleLinkPaths, res.StaleLinkPathsDocs)
	}
}

// Given a task link whose basename matches nothing under tasks/, When links are checked, Then it
// stays broken — resolution is not a free pass, a genuinely missing task still fails (TASK-143).
func TestLinks_taskLinkGenuinelyMissingStaysBroken(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/todo/100-ref.md"
	writeFile(t, root, referrer, "# 100\n\nSee [gone](../done/999-not-anywhere.md).\n")
	inv := mustInventory(t, root, referrer)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected a genuinely missing task link to stay broken")
	}
	if res.BrokenLinks != 1 {
		t.Fatalf("broken_links=%d want 1; detail=%v", res.BrokenLinks, res.BrokenDetail)
	}
}

// Given a task link whose basename matches more than one file under tasks/, When links are
// checked, Then it fails as ambiguous — the checker refuses to guess which one the link meant
// (TASK-143).
func TestLinks_ambiguousTaskLinkIsAnError(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/todo/100-ref.md"
	// The link points into archive/ (absent); the basename lives in BOTH todo/ and done/.
	writeFile(t, root, referrer, "# 100\n\nSee [dup](../archive/200-dup.md).\n")
	writeFile(t, root, "tasks/todo/200-dup.md", "# 200 todo\n")
	writeFile(t, root, "tasks/done/200-dup.md", "# 200 done\n")
	inv := mustInventory(t, root, referrer, "tasks/todo/200-dup.md", "tasks/done/200-dup.md")

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected an ambiguous task link to fail the gate")
	}
}

// Given a task path inside inline code (a verify: binding) whose target moved to another state
// directory, When Check runs, Then it resolves — the link scan cannot see code, so without this
// the binding would rot silently when the task is archived (TASK-143).
func TestLinks_resolvesMovedInlineCodeTaskPath(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/todo/100-ref.md"
	moved := "tasks/done/153-app-up.md"
	writeFile(t, root, referrer, "---\nid: TASK-100\nstatus: todo\n---\n\n# 100\n\n[self](100-ref.md)\n\nverify: `grep -c x tasks/todo/153-app-up.md`\n")
	writeFile(t, root, moved, "---\nid: TASK-153\nstatus: done\n---\n\n# 153\n")
	inv := mustInventory(t, root, referrer, moved)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if !res.OK {
		t.Fatalf("expected the moved inline-code task path to resolve; detail=%v", res.BrokenDetail)
	}
}

// Given a task path inside inline code that matches nothing under tasks/, When Check runs, Then
// it fails — inline-code coverage is not a free pass, a genuinely missing binding still breaks
// the gate (TASK-143).
func TestLinks_inlineCodeTaskPathGenuinelyMissingFails(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/todo/100-ref.md"
	writeFile(t, root, referrer, "# 100\n\n[self](100-ref.md)\n\nverify: `grep -c x tasks/done/999-gone.md`\n")
	inv := mustInventory(t, root, referrer)

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected a genuinely-missing inline-code task path to fail the gate")
	}
	var names strings.Builder
	for _, d := range res.BrokenDetail {
		names.WriteString(d)
		names.WriteString("\n")
	}
	if !strings.Contains(names.String(), "999-gone") {
		t.Fatalf("expected the broken detail to name the missing inline path; detail=%v", res.BrokenDetail)
	}
}

// Given a task path inside inline code whose basename matches more than one file under tasks/,
// When Check runs, Then it fails as ambiguous — the inline-code path has the same one/zero/many
// rule as a markdown link (TASK-143 review M2).
func TestLinks_ambiguousInlineCodeTaskPathIsAnError(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/todo/100-ref.md"
	writeFile(t, root, referrer, "# 100\n\n[self](100-ref.md)\n\nverify: `tasks/archive/200-dup.md`\n")
	writeFile(t, root, "tasks/todo/200-dup.md", "# 200 todo\n")
	writeFile(t, root, "tasks/done/200-dup.md", "# 200 done\n")
	inv := mustInventory(t, root, referrer, "tasks/todo/200-dup.md", "tasks/done/200-dup.md")

	res := Check(CheckInput{Root: root, Inventory: inv})
	if res.OK {
		t.Fatal("expected an ambiguous inline-code task path to fail the gate")
	}
}

// Given a moved task link that carries an anchor, When Check runs, Then the anchor is validated
// against the RESOLVED file (the one the link now points at by basename), not the stale literal
// path (TASK-143 review M3).
func TestLinks_movedTaskLinkAnchorCheckedAgainstResolved(t *testing.T) {
	root := t.TempDir()
	referrer := "tasks/archive/113-old.md"
	moved := "tasks/done/153-app-up.md"
	writeFile(t, root, referrer, "---\nid: TASK-113\nstatus: done\n---\n\n# 113\n\nSee [153 section](../todo/153-app-up.md#the-heading).\n")
	writeFile(t, root, moved, "---\nid: TASK-153\nstatus: done\n---\n\n# 153\n\n## The Heading\n")
	inv := mustInventory(t, root, referrer, moved)

	if res := Check(CheckInput{Root: root, Inventory: inv}); !res.OK {
		t.Fatalf("expected the moved link's anchor to resolve against the moved file; detail=%v", res.BrokenDetail)
	}

	// Same link, anchor absent from the resolved file → broken. Asserted on the anchor named in
	// the detail, not on !res2.OK: the fixture writes a card under tasks/archive/, so the
	// archive frontmatter guard also runs over it, and any failure of that check would satisfy
	// a bare !OK and let this test pass while the anchor logic it owns was broken.
	writeFile(t, root, moved, "# 153\n\n## Some Other Heading\n")
	inv2 := mustInventory(t, root, referrer, moved)
	res2 := Check(CheckInput{Root: root, Inventory: inv2})
	if res2.BrokenLinks != 1 {
		t.Fatalf("broken_links=%d want 1; detail=%v errors=%v", res2.BrokenLinks, res2.BrokenDetail, res2.Errors)
	}
	if !containsAny(res2.BrokenDetail, "#the-heading") {
		t.Fatalf("expected the broken detail to name the absent anchor; detail=%v", res2.BrokenDetail)
	}
}
