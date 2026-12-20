//go:build !darwin && !linux

package cirun

import "os"

func logAllocated(os.FileInfo) (int64, bool) { return 0, false }
