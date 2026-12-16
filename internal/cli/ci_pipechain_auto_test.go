package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/spf13/cobra"
)

func TestAutomaticReuseRequiresExternalPolicyAndProfile(t *testing.T) {
	root := t.TempDir()
	profile := config.CIProfile{Description: "profile"}
	hash, err := profileSHA256(profile)
	if err != nil || len(hash) != 64 {
		t.Fatalf("profile hash %q %v", hash, err)
	}
	other, err := profileSHA256(config.CIProfile{Description: "different"})
	if err != nil || hash == other {
		t.Fatal("profile changes must change digest")
	}
	path := filepath.Join(root, "policy.json")
	data, err := json.Marshal(autoReuseConfig{Root: root, Profile: "dev", ProfileSHA256: hash})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	reused, err := automaticPipechainReuse(context.Background(), cmd, path, root, "dev", profile)
	if err == nil || reused || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("repository policy accepted: %v", err)
	}
}

func TestStandardContractDeclinesAutomaticReuseWithoutMatchingEvidence(t *testing.T) {
	if standardContractAllowsAutomaticReuse(config.StandardCIContract, true) {
		t.Fatal("standard CI must run locally when the automatic reuse receipt cannot attest the contract")
	}
	if !standardContractAllowsAutomaticReuse("", true) {
		t.Fatal("legacy automatic reuse behavior changed")
	}
	if standardContractAllowsAutomaticReuse("", false) {
		t.Fatal("ineligible legacy reuse must remain disabled")
	}
	if pipechainSubmitAllowedForContract(config.StandardCIContract) {
		t.Fatal("submit-only Pipechain results cannot satisfy a standard CI entrypoint")
	}
	if !pipechainSubmitAllowedForContract("") {
		t.Fatal("legacy submit-only behavior changed")
	}
}
