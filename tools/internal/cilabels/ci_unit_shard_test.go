package cilabels

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The hosted unit shards must cover `go list ./...` exactly once: a package in
// no shard is a test that silently stops running.
func TestUnitShardsPartitionEveryPackage(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	data, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix map[string][]string `yaml:"matrix"`
			} `yaml:"strategy"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	shards := workflow.Jobs["unit-test"].Strategy.Matrix["shard"]
	if len(shards) < 2 {
		t.Fatalf("unit-test must declare its shards, got %q", shards)
	}
	lines := func(name string, args ...string) []string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = root
		cmd.Stderr = os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %q: %v", name, args, err)
		}
		return strings.Fields(string(out))
	}
	var got []string
	for _, shard := range shards {
		packages := lines("sh", "scripts/ci-unit-shard.sh", shard)
		if len(packages) == 0 {
			t.Errorf("shard %s is empty", shard)
		}
		got = append(got, packages...)
	}
	want := lines("go", "list", "./...")
	sort.Strings(got)
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("shards %q must cover every package exactly once\n got %q\nwant %q", shards, got, want)
	}

	cmd := exec.Command("sh", "scripts/ci-unit-shard.sh", "unknown")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Errorf("an unknown shard must fail instead of selecting %q", out)
	}
}

// CI selects a shard through the environment. The default recipe stays ./...,
// a selection failure stops before go test, and tests that run make themselves
// must not inherit the shard.
func TestUnitShardMakeRecipe(t *testing.T) {
	recipe := func(shard string) string {
		t.Helper()
		cmd := exec.Command("make", "-n", "test")
		cmd.Dir = filepath.Join("..", "..", "..")
		cmd.Env = append(os.Environ(), "UNIT_TEST_SHARD="+shard)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expand unit recipe: %v\n%s", err, out)
		}
		return string(out)
	}
	if out := recipe(""); !strings.Contains(out, "./...") || strings.Contains(out, "ci-unit-shard.sh") {
		t.Errorf("the default recipe must run every package: %s", out)
	}
	if out := recipe("rest"); strings.Contains(out, "./...") ||
		!strings.Contains(out, "packages=$(sh scripts/ci-unit-shard.sh rest) || exit 1;") || !strings.Contains(out, "$packages") {
		t.Errorf("a shard must run only its packages and stop when selection fails: %s", out)
	}
	makefile, err := os.ReadFile(filepath.Join("..", "..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(makefile), "\nunexport UNIT_TEST_SHARD\n") {
		t.Error("UNIT_TEST_SHARD must not reach tests that run make")
	}
}
