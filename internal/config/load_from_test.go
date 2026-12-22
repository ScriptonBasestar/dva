package config

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestForCIFromReadsEveryConfigFileThroughRead(t *testing.T) {
	dir := t.TempDir()
	// The files on disk differ, so a direct read would show.
	writeSopsTestFile(t, filepath.Join(dir, FileName), "ci: {profiles: {disk: {timeout: 1m, steps: [{name: a, run: a}]}}}\n")
	files := map[string]string{
		FileName:                               "modules: [extra]\nci: {profiles: {root: {timeout: 1m, steps: [{name: a, run: a}]}}}\n",
		filepath.Join(DotDirName, "extra.yml"): "ci: {profiles: {module: {timeout: 1m, steps: [{name: a, run: a}]}}}\n",
		"dva" + OverrideExt:                    "ci: {profiles: {override: {timeout: 1m, steps: [{name: a, run: a}]}}}\n",
	}
	read := func(path string) ([]byte, error) {
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil, err
		}
		if data, ok := files[rel]; ok {
			return []byte(data), nil
		}
		return nil, fs.ErrNotExist
	}
	profiles := func() []string {
		t.Helper()
		c, err := Load(dir, ForCIFrom(read))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for name := range c.CI.Profiles {
			names = append(names, name)
		}
		slices.Sort(names)
		return names
	}
	if got, want := profiles(), []string{"module", "override", "root"}; !slices.Equal(got, want) {
		t.Errorf("profiles = %v, want %v", got, want)
	}
	delete(files, "dva"+OverrideExt)
	if got, want := profiles(), []string{"module", "root"}; !slices.Equal(got, want) {
		t.Errorf("profiles without an override = %v, want %v", got, want)
	}

	broken := errors.New("object store is broken")
	_, err := Load(dir, ForCIFrom(func(path string) ([]byte, error) {
		if strings.HasSuffix(path, OverrideExt) {
			return nil, broken
		}
		return read(path)
	}))
	if !errors.Is(err, broken) {
		t.Errorf("error = %v, want the override read failure", err)
	}
}
