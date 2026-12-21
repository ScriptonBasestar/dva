package config

import (
	"fmt"
	"path/filepath"
	"strings"
)

// LoadSubprojects loads dva.yml from each sub-project path.
// Contract: when err == nil, the returned map contains every requested name.
// On any load failure the function returns nil, err (partial results are discarded).
// LoadOption values (e.g. SkipVersionCheck) apply to every file loaded for each subproject.
func LoadSubprojects(parentDir string, subs map[string]SubprojectConfig, opts ...LoadOption) (map[string]*Config, error) {
	var o loadOptions
	for _, opt := range opts {
		opt(&o)
	}

	result := make(map[string]*Config, len(subs))
	for name, sub := range subs {
		subPath := sub.Path
		if !filepath.IsAbs(subPath) {
			subPath = filepath.Join(parentDir, subPath)
		}
		subCfgPath := filepath.Join(subPath, FileName)
		cfg, err := loadFile(subCfgPath)
		if err != nil {
			return nil, fmt.Errorf("loading subproject %q (%s): %w", name, subCfgPath, err)
		}
		cfg.filePath = subCfgPath
		// Every declaration reachable from an imported child is subproject-owned,
		// including the ones its own modules and override contribute below. The
		// bridge refuses to write any of them from the parent session (§5-1).
		cfg.setEnvFileOrigin(cfg.EnvFile, EnvOriginSubproject, subCfgPath)
		// A subproject's own env_bridge is real for a session run directly inside
		// that subproject's directory, but has no representation from the parent's
		// side at all: subCfg here is never merged into the parent Config (see
		// resolveSubprojectImports, which imports only named plans), so nothing the
		// parent reads can observe it. TASK-281 §3-2 calls this "ignored", and this
		// is what makes it true structurally rather than by a check somewhere else.
		cfg.setEnvBridgeOrigin(cfg.EnvBridge, EnvBridgeOriginRoot, subCfgPath)
		if !o.skipVersionCheck {
			if err := checkConfigVersion(cfg); err != nil {
				return nil, fmt.Errorf("loading subproject %q (%s): %w", name, subCfgPath, err)
			}
		}

		// Load sub-project modules (same .sb/dva/*.yml pattern)
		if len(cfg.Modules) > 0 {
			modulesDir := filepath.Join(subPath, DotDirName)
			for _, mod := range cfg.Modules {
				modFile := filepath.Join(modulesDir, mod+".yml")
				modCfg, err := loadFile(modFile)
				if err != nil {
					return nil, fmt.Errorf("loading subproject %q module %q: %w", name, mod, err)
				}
				if !o.skipVersionCheck {
					if err := checkConfigVersion(modCfg); err != nil {
						return nil, fmt.Errorf("loading subproject %q module %q: %w", name, mod, err)
					}
				}
				if len(modCfg.Modules) > 0 {
					return nil, fmt.Errorf("loading subproject %q module %q: nested modules are not supported", name, mod)
				}
				if err := cfg.mergeFrom(modCfg); err != nil {
					return nil, fmt.Errorf("merging subproject %q module %q: %w", name, mod, err)
				}
				cfg.setEnvFileOrigin(modCfg.EnvFile, EnvOriginSubproject, modFile)
			}
		}

		// Load sub-project override
		overrideFile := filepath.Join(subPath, "dva.override.yml")
		if overCfg, err := loadFile(overrideFile); err == nil {
			if !o.skipVersionCheck {
				if err := checkConfigVersion(overCfg); err != nil {
					return nil, fmt.Errorf("loading subproject %q override: %w", name, err)
				}
			}
			if err := cfg.mergeFrom(overCfg); err != nil {
				return nil, fmt.Errorf("merging subproject %q override: %w", name, err)
			}
			cfg.setEnvFileOrigin(overCfg.EnvFile, EnvOriginSubproject, overrideFile)
		} else if !isAbsentOverrideFile(overrideFile, err) {
			return nil, fmt.Errorf("loading subproject %q override: %w", name, err)
		}

		if err := prepareEnvSourceDeclarations(cfg, o.ciProfileOnly); err != nil {
			return nil, fmt.Errorf("subproject %q: %w", name, err)
		}

		result[name] = cfg
	}
	return result, nil
}

func resolveSubprojectImports(cfg *Config, opts ...LoadOption) error {
	if len(cfg.Subprojects) == 0 {
		return nil
	}

	parentDir := cfg.FileDir()
	importedSubprojects := make(map[string]SubprojectConfig)
	for name, subproject := range cfg.Subprojects {
		if !hasSubprojectImports(subproject.Import) {
			continue
		}
		importedSubprojects[name] = subproject
	}
	if len(importedSubprojects) == 0 {
		return nil
	}

	subCfgs, err := LoadSubprojects(parentDir, importedSubprojects, opts...)
	if err != nil {
		return err
	}

	for subprojectName, subproject := range importedSubprojects {
		subCfg := subCfgs[subprojectName]
		if len(subproject.Import.Plans) > 0 {
			if _, err := finalizeLoadedConfig(subCfg); err != nil {
				return fmt.Errorf("finalizing imported plans from subproject %q: %w", subprojectName, err)
			}
		}

		subprojectPath := subproject.Path
		if !filepath.IsAbs(subprojectPath) {
			subprojectPath = filepath.Join(parentDir, subprojectPath)
		}

		for _, entry := range subproject.Import.Plans {
			name := strings.TrimSpace(entry.Name)
			if name == "" {
				return fmt.Errorf("subproject %q plan import name is required", subprojectName)
			}
			plan, ok := subCfg.Plans[name]
			if !ok {
				return fmt.Errorf("subproject %q plan %q not found", subprojectName, name)
			}
			// TASK-260 §3.3's second enforcement point: a child's composition
			// plan must not become importable, so an ancestor project never
			// needs to know the child composed it. The direct check in
			// validateCompositionPlans (composition_plan.go) alone would only
			// catch this once some root's composes: actually referenced it.
			if len(plan.Composes) > 0 {
				return fmt.Errorf("subproject %q plan %q is a composition plan (composes:) and cannot be imported", subprojectName, name)
			}

			canonicalName := subprojectName + "/" + name
			if _, exists := cfg.Plans[canonicalName]; exists {
				return fmt.Errorf("plan name collision: %q already exists", canonicalName)
			}

			importedPlan := cloneImportedPlan(plan, subCfg, subprojectPath)
			// TASK-366: recorded once, on the single clone both the canonical map entry
			// and its optional alias below point at, so ls/manifest can name the owning
			// subproject and tell canonical from alias without re-deriving either from
			// the map key.
			importedPlan.SubprojectName = subprojectName
			importedPlan.CanonicalAddress = canonicalName
			cfg.Plans[canonicalName] = importedPlan

			alias := strings.TrimSpace(entry.As)
			if alias != "" && alias != canonicalName {
				if _, exists := cfg.Plans[alias]; exists {
					return fmt.Errorf("plan alias collision: %q already exists", alias)
				}
				cfg.Plans[alias] = importedPlan
			}
		}

		for _, entry := range subproject.Import.Interactions {
			name := strings.TrimSpace(entry.Name)
			if name == "" {
				return fmt.Errorf("subproject %q interaction import name is required", subprojectName)
			}
			interaction, ok := subCfg.Interaction[name]
			if !ok {
				return fmt.Errorf("subproject %q interaction %q not found", subprojectName, name)
			}

			// TASK-263 §3 decision (b), third address form. An import renames the key to
			// `p/name`, which carries neither a reserved spelling nor a reserved colon
			// prefix, so nothing downstream would ever look at it again — the parent would
			// accept and route a key its own owner's validator rejects.
			if rejected, _, advice := subCfg.RejectsInteractionKey(name); rejected {
				return SubprojectKeyRejection(subprojectName, name, advice)
			}

			canonicalName := subprojectName + "/" + name
			if _, exists := cfg.Interaction[canonicalName]; exists {
				return fmt.Errorf("interaction name collision: %q already exists", canonicalName)
			}

			importedInteraction := cloneImportedInteraction(interaction, subCfg, subprojectPath)
			// TASK-333: recorded once, on the single clone both the canonical map entry
			// and its optional alias below point at, so ls/manifest can name the owning
			// subproject and tell canonical from alias without re-deriving either from
			// the map key.
			importedInteraction.SubprojectName = subprojectName
			importedInteraction.CanonicalAddress = canonicalName
			cfg.Interaction[canonicalName] = importedInteraction

			alias := strings.TrimSpace(entry.As)
			if alias != "" && alias != canonicalName {
				if _, exists := cfg.Interaction[alias]; exists {
					return fmt.Errorf("interaction alias collision: %q already exists", alias)
				}
				cfg.Interaction[alias] = importedInteraction
			}
		}

		for _, entry := range subproject.Import.Provision {
			name := strings.TrimSpace(entry.Name)
			if name == "" {
				return fmt.Errorf("subproject %q provision import name is required", subprojectName)
			}
			profile, ok := subCfg.Provision.Profiles[name]
			if !ok {
				return fmt.Errorf("subproject %q provision profile %q not found", subprojectName, name)
			}

			canonicalName := subprojectName + "/" + name
			if _, exists := cfg.Provision.Profiles[canonicalName]; exists {
				return fmt.Errorf("provision profile name collision: %q already exists", canonicalName)
			}

			importedProfile := append([]ProvisionItem(nil), profile...)
			cfg.Provision.Profiles[canonicalName] = importedProfile
			// TASK-366: record ownership, subproject and canonical address
			cfg.Provision.SetProfileIdentity(canonicalName, subprojectName, canonicalName, subCfg)

			alias := strings.TrimSpace(entry.As)
			if alias != "" && alias != canonicalName {
				if _, exists := cfg.Provision.Profiles[alias]; exists {
					return fmt.Errorf("provision profile alias collision: %q already exists", alias)
				}
				cfg.Provision.Profiles[alias] = importedProfile
				// Same *Config and canonical address as the canonical name: the alias is
				// another route to one import, so the two must resolve identically.
				cfg.Provision.SetProfileIdentity(alias, subprojectName, canonicalName, subCfg)
			}
		}
	}

	return nil
}

func hasSubprojectImports(imports *SubprojectImportConfig) bool {
	return imports != nil &&
		(len(imports.Plans) > 0 ||
			len(imports.Interactions) > 0 ||
			len(imports.Provision) > 0)
}

func cloneImportedPlan(plan *PlanConfig, owner *Config, subprojectPath string) *PlanConfig {
	if plan == nil {
		return nil
	}
	clone := *plan
	clone.SubprojectPath = subprojectPath
	clone.owner = owner
	if plan.EndpointTags != nil {
		clone.EndpointTags = append([]string(nil), plan.EndpointTags...)
	}
	if plan.Vars != nil {
		clone.Vars = copyStringMap(plan.Vars)
	}
	if plan.Entries != nil {
		clone.Entries = make([]PlanEntry, len(plan.Entries))
		copy(clone.Entries, plan.Entries)
		for i := range clone.Entries {
			if clone.Entries[i].Vars != nil {
				clone.Entries[i].Vars = copyStringMap(clone.Entries[i].Vars)
			}
			if clone.Entries[i].DependsOn != nil {
				clone.Entries[i].DependsOn = append([]string(nil), clone.Entries[i].DependsOn...)
			}
			if clone.Entries[i].Profiles != nil {
				clone.Entries[i].Profiles = append([]string(nil), clone.Entries[i].Profiles...)
			}
			if clone.Entries[i].Services != nil {
				clone.Entries[i].Services = append([]string(nil), clone.Entries[i].Services...)
			}
		}
	}
	return &clone
}

func cloneImportedInteraction(command *InteractionCommand, owner *Config, subprojectPath string) *InteractionCommand {
	if command == nil {
		return nil
	}

	clone := *command
	clone.SubprojectPath = subprojectPath
	clone.owner = owner
	if command.Environment != nil {
		clone.Environment = copyStringMap(command.Environment)
	}
	if command.CommandLines != nil {
		clone.CommandLines = append([]string(nil), command.CommandLines...)
	}
	if command.Tags != nil {
		clone.Tags = append([]string(nil), command.Tags...)
	}
	if command.Steps != nil {
		clone.Steps = append([]ProvisionItem(nil), command.Steps...)
	}
	if command.Before != nil {
		clone.Before = append([]ProvisionItem(nil), command.Before...)
	}
	if command.Replace != nil {
		clone.Replace = append([]ProvisionItem(nil), command.Replace...)
	}
	if command.After != nil {
		clone.After = append([]ProvisionItem(nil), command.After...)
	}

	if command.Subcommands != nil {
		clone.Subcommands = make(map[string]*InteractionCommand, len(command.Subcommands))
		for name, sub := range command.Subcommands {
			// Subcommands inherit the same owner: a nested route is still one import,
			// and InteractionTree.Find can return the nested node directly.
			clone.Subcommands[name] = cloneImportedInteraction(sub, owner, subprojectPath)
		}
	}

	return &clone
}
