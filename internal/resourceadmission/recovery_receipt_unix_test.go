//go:build darwin || linux || freebsd || netbsd || openbsd

package resourceadmission

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const receiptTestID = "0123456789abcdef0123456789abcdef"

func writeTestReceipt(t *testing.T, dir string, payload any, mode os.FileMode) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, receiptTestID+".recovery-receipt")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func receiptPayload(evidence any) map[string]any {
	raw, _ := json.Marshal(evidence)
	return map[string]any{"schema": "dva-resource-recovery/1", "claim_base64": []byte("{}"), "evidence_base64": raw}
}

func TestRecoveryReceiptAllowsRemoval(t *testing.T) {
	cases := []struct {
		name    string
		write   func(t *testing.T, dir string)
		allowed bool
		wantErr bool
	}{
		{name: "missing receipt allows", write: func(*testing.T, string) {}, allowed: true},
		{name: "machine evidence allows", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, receiptPayload(map[string]any{"claim_id": receiptTestID, "workload_ended": true}), 0400)
		}, allowed: true},
		{name: "operator ended allows", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, receiptPayload(map[string]any{"workload_state": "ended", "extra": 1}), 0400)
		}, allowed: true},
		{name: "unknown workload retains", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, receiptPayload(map[string]any{"workload_state": "unknown"}), 0400)
		}},
		{name: "writable receipt is refused", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, receiptPayload(map[string]any{"workload_state": "ended"}), 0600)
		}, wantErr: true},
		{name: "wrong schema is refused", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, map[string]any{"schema": "other/1"}, 0400)
		}, wantErr: true},
		{name: "missing evidence is refused", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, map[string]any{"schema": "dva-resource-recovery/1", "claim_base64": []byte("{}")}, 0400)
		}, wantErr: true},
		{name: "empty evidence is refused", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, map[string]any{"schema": "dva-resource-recovery/1", "evidence_base64": ""}, 0400)
		}, wantErr: true},
		{name: "null evidence field is refused", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, map[string]any{"schema": "dva-resource-recovery/1", "evidence_base64": nil}, 0400)
		}, wantErr: true},
		{name: "evidence of JSON null is refused", write: func(t *testing.T, dir string) {
			writeTestReceipt(t, dir, map[string]any{"schema": "dva-resource-recovery/1", "evidence_base64": []byte("null")}, 0400)
		}, wantErr: true},
		{name: "receipt over 64 KiB is refused", write: func(t *testing.T, dir string) {
			payload := receiptPayload(map[string]any{"workload_state": "ended"})
			payload["padding"] = strings.Repeat("x", recoveryReceiptLimit)
			writeTestReceipt(t, dir, payload, 0400)
		}, wantErr: true},
		{name: "symlink is refused", write: func(t *testing.T, dir string) {
			target := filepath.Join(dir, "target")
			if err := os.WriteFile(target, []byte("{}"), 0400); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(dir, receiptTestID+".recovery-receipt")); err != nil {
				t.Fatal(err)
			}
		}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.write(t, dir)
			allowed, err := RecoveryReceiptAllowsRemoval(dir, receiptTestID)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v", allowed, tc.allowed)
			}
		})
	}
	if _, err := RecoveryReceiptAllowsRemoval(t.TempDir(), "bad"); err == nil {
		t.Fatal("an invalid claim ID must be refused")
	}
}

func TestPolicyMismatchIsTyped(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}, AgingInterval: "1m"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	held, err := Acquire(ctx, dir, p, "first", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Complete(ctx) }()
	if _, err := Acquire(ctx, dir, p, "second", "light", "normal"); !errors.Is(err, ErrPolicyMismatch) {
		t.Fatalf("Acquire = %v, want ErrPolicyMismatch", err)
	}
	if _, err := Status(ctx, dir, "second"); !errors.Is(err, ErrPolicyMismatch) {
		t.Fatalf("Status = %v, want ErrPolicyMismatch", err)
	}
	if ErrPolicyMismatch.Error() != "resource policy differs from existing state" {
		t.Fatal("ErrPolicyMismatch keeps the earlier message")
	}
}
