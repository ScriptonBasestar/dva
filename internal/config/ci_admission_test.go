package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdmissionModes(t *testing.T) {
	for _, tc := range []struct {
		mode  string
		valid bool
	}{{"", true}, {"required", true}, {"when-policy-configured", true}, {"optional", false}} {
		p := CIProfile{Timeout: "1m", MaxParallel: 1, Admission: &CIAdmission{Mode: tc.mode, Class: "heavy", Priority: "normal", WaitTimeout: "1m"}, Steps: []CIStep{{Name: "one", Run: "true"}}}
		if err := validateCIProfile("full", p); (err == nil) != tc.valid {
			t.Errorf("mode %q: %v", tc.mode, err)
		}
	}
}

func TestAdmissionCores(t *testing.T) {
	cores := func(n int) *int { return &n }
	for _, tc := range []struct {
		cores *int
		valid bool
	}{{nil, true}, {cores(1), true}, {cores(8), true}, {cores(0), false}, {cores(-1), false}} {
		p := CIProfile{Timeout: "1m", MaxParallel: 1, Admission: &CIAdmission{Class: "light", Priority: "normal", WaitTimeout: "1m", Cores: tc.cores}, Steps: []CIStep{{Name: "one", Run: "true"}}}
		if err := validateCIProfile("full", p); (err == nil) != tc.valid {
			t.Errorf("cores %v: %v", tc.cores, err)
		}
		if got, want := p.Admission.DeclaredCores(), 0; tc.cores != nil {
			want = *tc.cores
			if got != want {
				t.Errorf("DeclaredCores = %d, want %d", got, want)
			}
		} else if got != want {
			t.Errorf("DeclaredCores without cores = %d, want 0", got)
		}
	}
	var none *CIAdmission
	if none.DeclaredCores() != 0 {
		t.Error("nil admission declares cores")
	}
}

func TestAdmissionCoresLoadsFromYAML(t *testing.T) {
	dir := t.TempDir()
	data := "ci:\n  profiles:\n    full:\n      timeout: 1m\n      admission: {class: heavy, priority: normal, wait_timeout: 5m, cores: 3}\n      steps:\n        - name: one\n          run: 'true'\n"
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.CI.Profiles["full"].Admission.DeclaredCores(); got != 3 {
		t.Fatalf("admission.cores = %d, want 3", got)
	}
	bad := strings.Replace(data, "cores: 3", "cores: 0", 1)
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(bad), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "admission.cores") {
		t.Fatalf("cores 0 accepted: %v", err)
	}
}

func TestAdmissionRejectsOCIAndNestedCI(t *testing.T) {
	base := CIProfile{Timeout: "1m", MaxParallel: 1, Admission: &CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "1m"}, Steps: []CIStep{{Name: "one", Run: "true"}}}
	if err := validateCIProfile("full", base); err != nil {
		t.Fatal(err)
	}
	base.Steps[0].ChildCI = CIChildIndependentRoot
	if err := validateCIProfile("full", base); err == nil {
		t.Fatal("nested CI accepted")
	}
	base.Steps[0].ChildCI = ""
	base.Steps[0].OCI = &CIOCI{}
	if err := validateCIProfile("full", base); err == nil {
		t.Fatal("OCI accepted")
	}
}
