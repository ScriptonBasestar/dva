package statedir

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// tree lists every path under base, to show that resolving changed nothing.
func tree(t *testing.T, base string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(base, func(path string, _ fs.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestGroupDirResolvesWithoutChangingState(t *testing.T) {
	const metrics = "dva-project-ci-metrics"
	for name, tc := range map[string]struct {
		tool string
		dirs []string
		link bool
		want string
	}{
		"fresh base":             {tool: Tool, want: "sb/dva"},
		"current layout":         {tool: Tool, dirs: []string{"sb/dva/ci"}, want: "sb/dva"},
		"earlier layout":         {tool: Tool, dirs: []string{"dva/ci"}, want: "dva"},
		"earlier, group exists":  {tool: Tool, dirs: []string{"dva/ci", "sb/other"}, want: "dva"},
		"earlier named":          {tool: metrics, dirs: []string{metrics + "/key"}, want: metrics},
		"alias of a moved state": {tool: metrics, dirs: []string{"sb/" + metrics}, link: true, want: "sb/" + metrics},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			for _, dir := range tc.dirs {
				if err := os.MkdirAll(filepath.Join(base, filepath.FromSlash(dir)), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if tc.link {
				if err := os.Symlink(filepath.Join(Group, tc.tool), filepath.Join(base, tc.tool)); err != nil {
					t.Fatal(err)
				}
			}
			before := tree(t, base)
			got, err := GroupDir(base, tc.tool)
			if err != nil {
				t.Fatal(err)
			}
			if want := filepath.Join(base, filepath.FromSlash(tc.want)); got != want {
				t.Errorf("dir = %s, want %s", got, want)
			}
			if after := tree(t, base); !slices.Equal(after, before) {
				t.Errorf("resolving changed the state tree: %v, was %v", after, before)
			}
		})
	}
}

func TestGroupDirRefusesAmbiguousState(t *testing.T) {
	split := t.TempDir()
	for _, dir := range []string{filepath.Join(split, Tool), filepath.Join(split, Group, Tool)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RootUnder(split); err == nil {
		t.Error("expected an error when both the earlier and the current state exist")
	}

	file := t.TempDir()
	if err := os.WriteFile(filepath.Join(file, Tool), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RootUnder(file); err == nil {
		t.Error("expected an error when the earlier state is not a directory")
	}
}
