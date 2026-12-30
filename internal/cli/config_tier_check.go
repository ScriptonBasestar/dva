package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"

	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

// tierVocabulary is supplied explicitly by the caller. The owner of the
// vocabulary decides the canonical values and aliases for each axis.
type tierVocabulary struct {
	Aliases map[string]map[string][]string
}

// A map unmarshal silently retains one value for repeated JSON keys. Reject
// duplicates even in unused fields so the caller's vocabulary is unambiguous.
func rejectDuplicateVocabularyKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]bool)
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return fmt.Errorf("invalid vocabulary object key")
			}
			if seen[name] {
				return fmt.Errorf("duplicate vocabulary object key %q", name)
			}
			seen[name] = true
			if err := rejectDuplicateVocabularyKeys(decoder); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := rejectDuplicateVocabularyKeys(decoder); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}

func decodeTierVocabulary(data []byte) (tierVocabulary, error) {
	var fields map[string]json.RawMessage
	var vocabulary tierVocabulary
	if err := json.Unmarshal(data, &fields); err != nil {
		return vocabulary, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := rejectDuplicateVocabularyKeys(decoder); err != nil {
		return vocabulary, err
	}

	var version int
	if err := json.Unmarshal(fields["schema_version"], &version); err != nil {
		return vocabulary, fmt.Errorf("invalid vocabulary schema_version: %w", err)
	}
	if version != 1 {
		return vocabulary, fmt.Errorf("unsupported vocabulary schema version %d", version)
	}
	if err := json.Unmarshal(fields["aliases"], &vocabulary.Aliases); err != nil {
		return vocabulary, fmt.Errorf("invalid vocabulary aliases: %w", err)
	}
	return vocabulary, nil
}

var vocabularyToken = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func (v tierVocabulary) axis(name string) (map[string]string, error) {
	entries := v.Aliases[name]
	if len(entries) == 0 {
		return nil, fmt.Errorf("vocabulary has no %s axis", name)
	}
	lookup := make(map[string]string)
	for canonical, aliases := range entries {
		if aliases == nil {
			return nil, fmt.Errorf("%s vocabulary aliases must be an array", name)
		}
		for _, token := range append([]string{canonical}, aliases...) {
			if !vocabularyToken.MatchString(token) {
				return nil, fmt.Errorf("invalid token in %s vocabulary", name)
			}
			if _, exists := lookup[token]; exists {
				return nil, fmt.Errorf("duplicate token in %s vocabulary: %q", name, token)
			}
			lookup[token] = canonical
		}
	}
	return lookup, nil
}

type tierCheckResult struct {
	Target        string `json:"target"`
	Effective     string `json:"effective_tier,omitempty"`
	Proposed      string `json:"proposed_tier,omitempty"`
	Canonical     string `json:"canonical_proposed_tier,omitempty"`
	RuntimeMode   string `json:"runtime_mode,omitempty"`
	CanonicalMode string `json:"canonical_runtime_mode,omitempty"`
	Status        string `json:"status"`
}

func init() {
	registerCommands(configCmd, outputJSONDoc, newTierCheckCommand())
}

func newTierCheckCommand() *cobra.Command {
	var vocabularyFile string
	var result tierCheckResult

	cmd := &cobra.Command{
		Use:   "tier-check",
		Short: "Compare explicitly supplied deployment tier inputs offline",
		Long: "Compare a product-resolved deployment tier with a proposed tier using an explicit vocabulary JSON file. " +
			"Reports consistency, conflict or unverified status. Does not load project configuration, choose targets or apply environment inputs.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if result.Target == "" {
				return fmt.Errorf("--target requires an explicit target ID")
			}
			if vocabularyFile == "" {
				return fmt.Errorf("--vocabulary requires an explicit JSON file")
			}

			data, err := os.ReadFile(vocabularyFile)
			if err != nil {
				return fmt.Errorf("read vocabulary: %w", err)
			}
			vocabulary, err := decodeTierVocabulary(data)
			if err != nil {
				return fmt.Errorf("decode vocabulary: %w", err)
			}

			tier, err := vocabulary.axis("deployment_tier")
			if err != nil {
				return err
			}
			runtime, err := vocabulary.axis("runtime_mode")
			if err != nil {
				return err
			}
			report := result
			if cmd.Flags().Changed("effective-tier") {
				if canonical, ok := tier[report.Effective]; !ok || canonical != report.Effective {
					return fmt.Errorf("--effective-tier requires a canonical deployment tier from the vocabulary")
				}
			}
			if cmd.Flags().Changed("proposed-tier") {
				report.Canonical = tier[report.Proposed]
				if report.Canonical == "" {
					return fmt.Errorf("--proposed-tier is not a registered deployment tier token")
				}
			}
			if cmd.Flags().Changed("runtime-mode") {
				report.CanonicalMode = runtime[report.RuntimeMode]
				if report.CanonicalMode == "" {
					return fmt.Errorf("--runtime-mode is not a registered runtime mode token")
				}
			}

			report.Status = "unverified"
			if report.Effective != "" && report.Canonical != "" {
				report.Status = "consistent"
				if report.Effective != report.Canonical {
					report.Status = "conflict"
				}
			}
			if jsonOutput {
				err = output.PrintJSON(report)
			} else {
				err = printTierCheck(cmd, report)
			}
			if err != nil {
				return err
			}
			if report.Status == "conflict" {
				return fmt.Errorf("effective and proposed deployment tiers conflict")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&vocabularyFile, "vocabulary", "", "Path to the caller-owned vocabulary JSON file")
	cmd.Flags().StringVar(&result.Target, "target", "", "Explicit target ID (opaque)")
	cmd.Flags().StringVar(&result.Effective, "effective-tier", "", "Product-resolved canonical deployment tier")
	cmd.Flags().StringVar(&result.Proposed, "proposed-tier", "", "Proposed deployment tier or alias")
	cmd.Flags().StringVar(&result.RuntimeMode, "runtime-mode", "", "Explicit runtime mode or alias")
	return cmd
}

func printTierCheck(cmd *cobra.Command, report tierCheckResult) error {
	_, err := fmt.Fprintf(cmd.OutOrStdout(),
		"Target: %q\nEffective tier: %q\nProposed tier: %q => %q\nRuntime mode: %q => %q\nStatus: %s\n",
		report.Target, report.Effective, report.Proposed, report.Canonical,
		report.RuntimeMode, report.CanonicalMode, report.Status)
	return err
}
