package cli

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

type ciStandardList struct {
	Schema              string          `json:"schema"`
	Contract            string          `json:"contract,omitempty"`
	ContractRevision    string          `json:"contract_revision,omitempty"`
	RequiredEntrypoints []string        `json:"required_entrypoints,omitempty"`
	OptionalProfiles    []string        `json:"optional_profiles"`
	Checks              []string        `json:"checks,omitempty"`
	StandardDefinition  json.RawMessage `json:"standard_definition,omitempty"`
}

func printCIList(c *config.Config) error {
	result := ciStandardList{Schema: "dva-ci-list/1", OptionalProfiles: []string{}}
	if c != nil && c.CI != nil {
		for name := range c.CI.Profiles {
			result.OptionalProfiles = append(result.OptionalProfiles, name)
		}
		sort.Strings(result.OptionalProfiles)
		if c.CI.Contract == config.StandardCIContract {
			result.Contract = config.StandardCIContract
			result.ContractRevision = config.StandardCIContractRevision
			result.RequiredEntrypoints = config.StandardCIEntrypointNames()
			for name := range c.CI.Checks {
				result.Checks = append(result.Checks, name)
			}
			sort.Strings(result.Checks)
			definition := config.StandardCIContractDefinition()
			if !json.Valid(definition) {
				return fmt.Errorf("embedded standard CI definition is invalid JSON")
			}
			result.StandardDefinition = definition
		}
	}
	return output.PrintJSON(result)
}
