package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestReceiptProvenanceRoundTrip(t *testing.T) {
	opts := Options{
		ConfigPath: "custom.yml",
		Env:        []string{"DVA_CI_TRIGGER=scheduled"},
		Profile: config.CIProfile{
			Timeout:   "3m",
			Admission: &config.CIAdmission{WaitTimeout: "5m"},
		},
	}
	prov, err := receiptProvenance(opts)
	if err != nil {
		t.Fatal(err)
	}
	if prov.ConfigPath != "custom.yml" || prov.Trigger != "scheduled" ||
		prov.ExecutionTimeout != "3m" || prov.AdmissionWaitTimeout != "5m" || len(prov.ProfileSHA256) != 64 {
		t.Fatalf("unexpected provenance: %+v", prov)
	}
	data, err := json.Marshal(Report{ID: "run", Status: "succeeded", Provenance: prov})
	if err != nil {
		t.Fatal(err)
	}
	var got Report
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Provenance == nil || *got.Provenance != *prov {
		t.Fatalf("round trip lost provenance: %+v", got.Provenance)
	}
	opts.QueueShare = true
	prov, _ = receiptProvenance(opts)
	if prov.Trigger != "queue_wait" {
		t.Fatalf("queue trigger = %q", prov.Trigger)
	}
	opts.Request = &RequestObservation{ID: "request"}
	prov, _ = receiptProvenance(opts)
	if prov.Trigger != "queue_drain" {
		t.Fatalf("drain trigger = %q", prov.Trigger)
	}
	opts.Request, opts.QueueShare = nil, false
	opts.Env = []string{"DVA_CI_TRIGGER=untrusted"}
	prov, _ = receiptProvenance(opts)
	if prov.Trigger != "direct" {
		t.Fatalf("unknown trigger accepted: %q", prov.Trigger)
	}
}

func TestReceiptProvenancePreservesDeviceWaitOnEarlyTimeout(t *testing.T) {
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_CI_PARENT_RUN", "")
	root, state := t.TempDir(), t.TempDir()
	policy := filepath.Join(root, "policy.json")
	if err := os.WriteFile(policy, []byte(`{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m"}`), 0600); err != nil {
		t.Fatal(err)
	}
	oldProbe := pressureProbe
	t.Cleanup(func() { pressureProbe = oldProbe })
	pressureProbe = func(context.Context) (string, bool) { return "busy", false }
	p := config.CIProfile{Timeout: "1s", MaxParallel: 1,
		Admission: &config.CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "20ms"},
		Steps:     []config.CIStep{{Name: "never", Run: "false"}},
	}
	report, err := Run(context.Background(), Options{Root: root, ConfigPath: "dva.yml",
		ProfileName: "full", StateDir: state, lockDirectory: state, deviceManaged: true,
		Env: []string{"DVA_RESOURCE_POLICY=" + policy}, Profile: p})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected device wait timeout: %v", err)
	}
	if report.Admission == nil || report.Admission.DeviceWaitDuration == nil || report.Admission.WaitDuration != nil {
		t.Fatalf("incorrect admission durations: %+v", report.Admission)
	}
	duration, err := time.ParseDuration(*report.Admission.DeviceWaitDuration)
	if err != nil || duration <= 0 {
		t.Fatalf("invalid device wait duration: %v %v", duration, err)
	}
	receipts, err := Status(state)
	if err != nil || len(receipts) != 1 || receipts[0].Admission.DeviceWaitDuration == nil ||
		receipts[0].Provenance == nil || receipts[0].Provenance.AdmissionWaitTimeout != "20ms" {
		t.Fatalf("receipt lost early timeout provenance: %+v %v", receipts, err)
	}
}
