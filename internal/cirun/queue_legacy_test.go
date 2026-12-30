//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestLegacyNamedSuccessor(t *testing.T) {
	t.Parallel()
	const spec = `ci:
  contract: standard
  queue_target: develop
  dev: &check
    timeout: 1m
    steps:
      - name: unit
        run: "true"
  commit: *check
  integrate: *check
  full: *check
  profiles:
    signed:
      timeout: 1m
      admission: {class: heavy, priority: normal, wait_timeout: 10s}
      steps:
        - name: unit
          run: "true"
`
	f := newTargetFixture(t)
	writeTreeFile(t, f.dev+"/dva.yml", spec)
	commitIntakeFixture(t, f.dev, "declare signed")
	record := func(label string) QueueRequestRecord {
		h := f.commit(t, f.dev, label)
		f.integrate(t, h)
		return f.recorded(t, IntakeRequest{Dir: f.dev, Head: h, Profile: "signed", QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	}
	a, b := record("first"), record("second")
	f.wantReplaced(t, a.ID, b.ID)
	a = f.record(t, a.ID)
	digest := b.RequiredProfile
	a.QueuePolicy, a.RequiredProfile, a.RequiredContract = "", "", ""
	b.RequiredProfile, b.RequiredContract = "", ""
	if err := f.store.writeRecord(a); err != nil {
		t.Fatal(err)
	}
	b.State, b.Attempts = RequestPass, 1
	replayReceipt(t, f, &b, "succeeded", digest, "e")
	body, err := os.ReadFile(b.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	applyCIContractEvidence(&report, Options{Contract: config.StandardCIContract, Entrypoint: b.Profile, Scope: "full"})
	completeCIContractEvidence(&report)
	report.Steps[0].Name = "unit"
	check := func(want string) {
		t.Helper()
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(b.Receipt, data, 0600); err != nil {
			t.Fatal(err)
		}
		res := f.store.ResolveSuccessor(t.Context(), a.ID)
		if res == nil || res.EffectiveResult != want || res.Satisfied != (want == RequestPass) {
			t.Fatalf("want %s got %+v", want, res)
		}
	}
	check(RequestPass)
	report.Steps[0].Name = "other"
	check("unresolved")
	report.Steps[0].Name = "unit"
	report.Provenance.ProfileSHA256 = strings.Repeat("a", 64)
	check("unresolved")
	if f.record(t, b.ID).RequiredProfile != "" {
		t.Fatal("lookup changed the stored binding")
	}
}
