package cli

import (
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestCISelectionIsDistinctAndIncludesPrerequisites(t *testing.T) {
	p := config.CIProfile{Steps: []config.CIStep{
		{Name: "prepare", Run: "true"},
		{Name: "all", Run: "true"},
		{Name: "docs", Run: "true", Selectable: true, SelectionOnly: true, TargetPattern: `docs/[a-z]+\.md`, DependsOn: []string{"prepare"}},
	}}
	ordinary, selection, identity, err := selectCIProfile("dev", p, "", "")
	if err != nil || selection != nil || identity != "dev" || len(ordinary.Steps) != 2 {
		t.Fatalf("ordinary run: %#v %v", ordinary, err)
	}
	selected, selection, identity, err := selectCIProfile("dev", p, "docs", "docs/index.md")
	if err != nil || selection == nil || identity == "dev" || len(selected.Steps) != 2 || selected.Steps[0].Name != "prepare" || selected.Steps[1].Name != "docs" || selected.Steps[1].SelectionOnly {
		t.Fatalf("selected run: %#v %v", selected, err)
	}
	_, _, other, err := selectCIProfile("dev", p, "docs", "docs/other.md")
	if err != nil || identity == other {
		t.Fatalf("target identity must differ: %q %q %v", identity, other, err)
	}
	for _, target := range []string{"", "docs/index.md;id", "../docs/index.md"} {
		if _, _, _, err := selectCIProfile("dev", p, "docs", target); err == nil {
			t.Errorf("accepted invalid target %q", target)
		}
	}
	if _, _, _, err := selectCIProfile("full", p, "docs", "docs/index.md"); err == nil {
		t.Fatal("full profile accepted selection")
	}
	if _, _, _, err := selectCIProfile("dev", p, "all", ""); err == nil {
		t.Fatal("undeclared selection accepted")
	}
}
