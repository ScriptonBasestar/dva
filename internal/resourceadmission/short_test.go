package resourceadmission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestShortSlotsFollowMachineSize(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct {
		name   string
		cpus   int
		memory uint64
		want   int
	}{
		{"workstation", 20, 64 * gib, 5},
		{"memory is the limit", 20, 24 * gib, 2},
		{"CPU is the limit", 10, 64 * gib, 2},
		{"laptop", 8, 16 * gib, 1},
		{"one CPU", 1, 64 * gib, 1},
		{"unknown memory", 20, 0, 1},
		{"large server", 256, 1 << 50, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShortSlots(tc.cpus, tc.memory); got != tc.want {
				t.Fatalf("ShortSlots(%d, %d) = %d, want %d", tc.cpus, tc.memory, got, tc.want)
			}
		})
	}
	if got := HostShortSlots(); got < 1 || got > maxShortSlots {
		t.Fatalf("host short slots out of range: %d", got)
	}
}

func TestAcquireShortLimitsHolders(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "resource")
	var held []*ShortSlot
	for range 2 {
		slot, err := AcquireShort(t.Context(), dir, 2)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, slot)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if slot, err := AcquireShort(ctx, dir, 2); slot != nil || !errors.Is(err, context.DeadlineExceeded) || SlotWaitReason(err) != shortSlotWait {
		t.Fatalf("third holder: %v %v", slot, err)
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	if slot, err := AcquireShort(canceled, dir, 2); slot != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled wait: %v %v", slot, err)
	}
	// A second release must not free a place someone else took meanwhile.
	if err := errors.Join(held[0].Release(), held[0].Release()); err != nil {
		t.Fatal(err)
	}
	again, err := AcquireShort(t.Context(), dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(again.Release(), held[1].Release()); err != nil {
		t.Fatal(err)
	}
	// Ordinary claims are counted in dir, by older releases too.
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("short check touched the ordinary claims: %v", err)
	}
}

func TestAcquireShortRejectsSlotCount(t *testing.T) {
	for _, slots := range []int{-1, 0, maxShortSlots + 1} {
		if slot, err := AcquireShort(t.Context(), filepath.Join(t.TempDir(), "resource"), slots); slot != nil || err == nil {
			t.Fatalf("accepted %d slots: %v %v", slots, slot, err)
		}
	}
}

func TestAcquireShortRejectsSharedLockFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "resource")
	slot, err := AcquireShort(t.Context(), dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := slot.Release(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir+shortSlotSuffix, "slot-1"), 0666); err != nil {
		t.Fatal(err)
	}
	if slot, err := AcquireShort(t.Context(), dir, 1); slot != nil || err == nil {
		t.Fatalf("accepted a shared lock file: %v %v", slot, err)
	}
}
