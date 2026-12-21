package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCIEnvFileSelection(t *testing.T) {
	for _, wrapper := range []bool{false, true} {
		dir := t.TempDir()
		files := "[base.env, {path: local.env, include_in_ci: false, sops_source: local.enc}, {path: end.env, include_in_ci: true, required: true}]"
		if wrapper {
			files = "{files: " + files + "}"
		}
		for name, data := range map[string]string{
			FileName:    "env_file: " + files + "\n",
			"base.env":  "CI_INPUT_EXAMPLE=base\n",
			"local.env": "LOCAL_INPUT_EXAMPLE=local\n",
			"end.env":   "CI_INPUT_EXAMPLE=last\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, opts := range [][]LoadOption{nil, {ForEnvInspection()}} {
			c, err := Load(dir, opts...)
			if err != nil {
				t.Fatal(err)
			}
			all := c.AllEnvFileConfigs()
			if len(all) != 3 || all[1].SopsSource != "local.enc" {
				t.Fatalf("runtime or bridge lost its metadata: %v", all)
			}
		}
		ci, err := Load(dir, ForCI())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ci.AllEnvFiles(), []string{"base.env", "end.env"}) || !ci.AllEnvFileConfigs()[1].Required {
			t.Fatalf("wrong CI input list: %v", ci.AllEnvFileConfigs())
		}
		env := ci.EnvFileScope()
		if err := LoadEnvFile(ci.EnvFile, dir, env); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(env.EnvSlice(), "LOCAL_INPUT_EXAMPLE=local") || !slices.Contains(env.EnvSlice(), "CI_INPUT_EXAMPLE=last") {
			t.Fatal("CI environment did not respect file scope or order")
		}
	}
}

func TestCIEnvFileDeclarationErrors(t *testing.T) {
	for _, decl := range []string{
		"{files: [local.env], include_in_ci: false}",
		"[{path: local.env, include_in_ci: 'false'}]",
		"[{path: local.env, include_in_ci: null}]",
		"[{path: local.env, required: true, include_in_ci: false}]",
		"{required: true, files: [{path: local.env, include_in_ci: false}]}",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte("env_file: "+decl+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, opts := range [][]LoadOption{nil, {ForCI()}, {ForEnvInspection()}} {
			if _, err := Load(dir, opts...); err == nil || !strings.Contains(err.Error(), "include_in_ci") {
				t.Fatalf("expected scope error for %s, got %v", decl, err)
			}
		}
	}
}
