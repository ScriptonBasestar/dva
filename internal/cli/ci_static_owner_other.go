//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cli

import "os"

func staticFileOwned(os.FileInfo) bool { return false }
