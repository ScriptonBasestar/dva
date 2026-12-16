// Command doccheck enforces the repository documentation gate (TASK-090 option B):
//
//   - links: every non-symlink inventory .md is scanned; relative targets and
//     heading anchors resolve against the git inventory (tracked + non-ignored
//     untracked); git symlink aliases (mode 120000) are skipped once
//   - size: every .md under docs/ and workflows/ is ≤500 lines and ≤10240 bytes,
//     with no per-file exemption; documents past 80% of either limit are
//     reported as HEADROOM warnings without failing the gate (TASK-405)
//     (`go run ./tools/doccheck --near-limit` lists them reproducibly)
//   - verify bindings: every `go test … -run …` written in inline code selects at
//     least one test declared in the tree, so a binding cannot name a test that
//     does not exist and still exit 0 (TASK-136)
//   - binding tools: grep and find run through the command builtin
//     (`command grep`) or an absolute path so agent shell wrappers cannot
//     change a criterion's corpus or output (TASK-221)
//   - archive frontmatter: every card under tasks/archive/ carries `id:` or
//     `type:`. Older ce tested those fields before testing whether the file was
//     archived, so a card missing both was audited against a format that
//     postdates it; fixed ce skips the archive before reading it and reports
//     nothing there. Neither build asserts this property — only this does, and
//     the upgrade widens its remit rather than retiring it (TASK-206)
//   - card identity scope: duplicate-card-id and duplicate-filename-number
//     checks resolve task zones by longest matching path prefix; CE's selected
//     strict-status dialect owns the zone/status contract (TASK-424)
//
// Exit 1 on vacuous runs (zero candidates, zero links, _test.go files that yield
// no test names, or archive files that yield no cards), broken links, oversized
// size-enforced docs, -run patterns selecting nothing, or archived cards missing
// both detection fields. Stdlib only — no third-party packages.
package main

import (
	"fmt"
	"os"
)

func main() {
	root, err := os.Getwd()
	if err != nil {
		fail(err)
	}
	args := os.Args[1:]
	if len(args) > 0 && (args[0] == "--near-limit" || args[0] == "-near-limit") {
		args = args[1:]
		if len(args) > 0 {
			root = args[0]
		}
		if err := runNearLimit(root); err != nil {
			fail(err)
		}
		return
	}
	if len(args) > 0 {
		root = args[0]
	}

	inv, err := LoadInventory(root)
	if err != nil {
		fail(err)
	}

	res := Check(CheckInput{Root: root, Inventory: inv})
	skillLinksChecked, skillLinkErrors, err := checkTargetSkillLinks(root, inv)
	if err != nil {
		fail(err)
	}
	res.SkillBundleLinksChecked = skillLinksChecked
	res.BrokenSkillBundleLinks = len(skillLinkErrors)
	res.SkillBundleLinkDetail = skillLinkErrors
	if len(skillLinkErrors) > 0 {
		res.Errors = append(res.Errors, fmt.Sprintf("%d broken bundled skill link(s)", len(skillLinkErrors)))
		res.OK = false
	}
	printReport(res)
	if !res.OK {
		os.Exit(1)
	}
}

func printReport(res Result) {
	fmt.Printf("markdown_candidates: %d\n", res.MarkdownCandidates)
	fmt.Printf("markdown_checked:    %d\n", res.MarkdownChecked)
	fmt.Printf("links_checked:       %d\n", res.LinksChecked)
	fmt.Printf("bundled_skill_links_checked: %d\n", res.SkillBundleLinksChecked)
	fmt.Printf("broken_bundled_skill_links: %d\n", res.BrokenSkillBundleLinks)
	fmt.Printf("symlinks_skipped:    %d\n", res.SymlinksSkipped)
	fmt.Printf("broken_links:        %d\n", res.BrokenLinks)
	fmt.Printf("stale_link_paths:   %d\n", res.StaleLinkPaths)
	fmt.Printf("stale_link_paths_docs: %d\n", res.StaleLinkPathsDocs)
	fmt.Printf("stale_link_paths_archive: %d (suppressed, ISSUE-036)\n", res.StaleLinkPathsArchive)
	fmt.Printf("oversized_docs:      %d\n", res.OversizedDocs)
	fmt.Printf("headroom_docs:       %d\n", res.HeadroomDocs)
	fmt.Printf("test_funcs_found:    %d (from %d _test.go files)\n", res.TestFuncsFound, res.TestFilesSwept)
	fmt.Printf("run_patterns:        %d\n", res.RunPatternsChecked)
	fmt.Printf("unmatched_run:       %d\n", res.UnmatchedRunFlags)
	fmt.Printf("escaped_pipe_bindings: %d\n", res.EscapedPipeBindings)
	fmt.Printf("abs_checkout_bindings: %d\n", res.AbsCheckoutBindings)
	fmt.Printf("external_corpus_bindings: %d\n", res.ExternalCorpusBindings)
	fmt.Printf("task_bodies_swept: %d\n", res.TaskBodiesSwept)
	fmt.Printf("wrapped_tool_bindings: %d\n", res.WrappedToolBindings)
	fmt.Printf("bare_tool_bindings: %d\n", res.BareToolBindings)
	fmt.Printf("inverted_grep_bindings: %d\n", res.InvertedGrepBindings)
	fmt.Printf("bare_suite_bindings: %d\n", res.BareSuiteBindings)
	fmt.Printf("existing_todo_test_bindings: %d\n", res.ExistingTodoTestNames)
	fmt.Printf("gate_recursion_bindings: %d\n", res.GateRecursionBindings)
	fmt.Printf("archive_cards:       %d (from %d file(s) under %s)\n", res.ArchiveCards, res.ArchiveFilesSeen, archivePrefix)
	fmt.Printf("archive_missing:     %d\n", res.ArchiveMissing)
	fmt.Printf("board_dirs_seen:     %d (undeclared: %d)\n", res.BoardDirsSeen, res.UndeclaredBoardDirs)
	fmt.Printf("issue_cards:         %d (read %d)\n", res.IssueCardsSeen, res.IssueCardsRead)
	fmt.Printf("ownership_unclassified: %d\n", res.OwnershipUnclassified)
	fmt.Printf("ownership_mismatched:   %d\n", res.OwnershipMismatched)
	fmt.Printf("ownership_unreasoned:   %d\n", res.OwnershipUnreasoned)
	fmt.Printf("upstream_owned:      %d\n", res.UpstreamOwned)
	fmt.Printf("upstream_unref:      %d\n", res.UpstreamUnrefed)
	fmt.Printf("card_ids:            %d (duplicate: %d)\n", res.CardIDsSeen, res.DuplicateCardIDs)
	fmt.Printf("filename_numbers:    %d (duplicate: %d)\n", res.FilenameNumbersSeen, res.DuplicateFilenameNums)
	for _, d := range res.OversizedDetail {
		fmt.Printf("  OVERSIZE %s\n", d)
	}
	for _, d := range res.HeadroomDetail {
		fmt.Printf("  HEADROOM %s\n", d)
	}
	for _, d := range res.BrokenDetail {
		fmt.Printf("  BROKEN   %s\n", d)
	}
	for _, d := range res.SkillBundleLinkDetail {
		fmt.Printf("  SKILL-BUNDLE %s\n", d)
	}
	for _, d := range res.StaleLinkPathDetail {
		fmt.Printf("  STALE    %s\n", d)
	}
	for _, d := range res.UnmatchedRunDetail {
		fmt.Printf("  NO-TESTS %s\n", d)
	}
	for _, d := range res.PortabilityDetail {
		fmt.Printf("  PORTABLE %s\n", d)
	}
	for _, d := range res.ArchiveDetail {
		fmt.Printf("  ARCHIVE  %s\n", d)
	}
	for _, d := range res.UpstreamDetail {
		fmt.Printf("  UPSTREAM %s\n", d)
	}
	for _, d := range res.DuplicateIDDetail {
		fmt.Printf("  DUP-ID   %s\n", d)
	}
	for _, d := range res.DuplicateFilenameDetail {
		fmt.Printf("  DUP-NUM  %s\n", d)
	}
	for _, d := range res.UndeclaredBoardDirDetail {
		fmt.Printf("  BOARD-DIR %s\n", d)
	}
	for _, e := range res.Errors {
		fmt.Printf("  ERROR    %s\n", e)
	}
	if res.OK {
		fmt.Println("doc-check: OK")
	} else {
		fmt.Println("doc-check: FAIL")
	}
}

func fail(err error) {
	fmt.Fprintf(os.Stderr, "doccheck: %v\n", err)
	os.Exit(2)
}
