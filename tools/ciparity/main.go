// Command ciparity checks that the DVA profiles delegate documentation checks
// to the same native Make target as recovery and hosted CI.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func main() {
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	data, err := os.ReadFile(filepath.Join(root, "dva.yml"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "ciparity: %v\n", err)
		os.Exit(2)
	}
	cfg, _, err := config.ValidateConfigBytes(data)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ciparity: %v\n", err)
		os.Exit(2)
	}
	if err := validateDocsSteps(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "ciparity: %v\n", err)
		os.Exit(1)
	}
	fmt.Println("ciparity: OK — dev, core, full and audit use make doc-check")
}

func validateDocsSteps(cfg *config.Config) error {
	if cfg.CI == nil {
		return errors.New("no ci declared")
	}
	var findings []error
	for _, name := range []string{"dev", "core", "full", "audit"} {
		profile, err := cfg.ResolveCIProfile(name)
		if err != nil {
			findings = append(findings, err)
			continue
		}
		if err := validateDocsStep(name, profile); err != nil {
			findings = append(findings, err)
		}
	}
	return errors.Join(findings...)
}

func validateDocsStep(name string, profile config.CIProfile) error {
	for _, step := range profile.Steps {
		if step.Name == "docs" {
			if step.Run == "make doc-check" && step.Condition == nil {
				return nil
			}
			break
		}
	}
	return fmt.Errorf("ci profile %q must run make doc-check in an unconditional docs step", name)
}
