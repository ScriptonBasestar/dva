package resourceadmission

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

const (
	maxShortSlots   = 5
	shortSlotCPUs   = 4
	shortSlotMemory = 12 << 30
	shortSlotWait   = "short check slots"
	shortSlotSuffix = "-short"
)

// ShortSlot holds one of this machine's places for a check that ends within
// seconds. It is a kernel lock, so a killed DVA gives the place back at once.
type ShortSlot struct{ file *os.File }

// ShortSlots reports how many short checks may run at once on a machine with
// this many CPUs and this much memory. Unknown memory counts as the smallest.
func ShortSlots(cpus int, memory uint64) int {
	slots := min(maxShortSlots, cpus/shortSlotCPUs)
	if room := memory / shortSlotMemory; room < maxShortSlots {
		slots = min(slots, int(room))
	}
	return max(1, slots)
}

// HostShortSlots applies ShortSlots to this machine.
func HostShortSlots() int { return ShortSlots(runtime.NumCPU(), totalMemory()) }

// AcquireShort takes a free place beside the ordinary claims in dir, never
// among them: a running heavy check neither delays a short one nor counts it.
func AcquireShort(ctx context.Context, dir string, slots int) (*ShortSlot, error) {
	if slots < 1 || slots > maxShortSlots {
		return nil, fmt.Errorf("short check slots must be 1 to %d", maxShortSlots)
	}
	dir = filepath.Clean(dir) + shortSlotSuffix
	if err := privateDirectory(dir); err != nil {
		return nil, err
	}
	for {
		for i := 1; i <= slots; i++ {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			slot, err := tryShort(filepath.Join(dir, fmt.Sprintf("slot-%d", i)))
			if err != nil || slot != nil {
				return slot, err
			}
		}
		if err := waitForSlot(ctx, shortSlotWait); err != nil {
			return nil, err
		}
	}
}

// A busy place is not an error: it returns no slot.
func tryShort(path string) (*ShortSlot, error) {
	f, err := openPrivateRegular(path, os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, err
	}
	if err = tryLock(f); err != nil {
		if closeErr := f.Close(); closeErr != nil || !busy(err) {
			return nil, errors.Join(err, closeErr)
		}
		return nil, nil
	}
	// Check after locking, so a replaced file cannot grant a second holder.
	if err = privateLockFile(f, path); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return &ShortSlot{file: f}, nil
}

func privateLockFile(f *os.File, path string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || !owned(info) || !current.Mode().IsRegular() || !os.SameFile(info, current) {
		return errors.New("resource lock is not a private regular file")
	}
	return nil
}

// Release gives the place back. Releasing twice is harmless.
func (s *ShortSlot) Release() error {
	if s == nil || s.file == nil {
		return nil
	}
	f := s.file
	s.file = nil
	return errors.Join(unlock(f), f.Close())
}
