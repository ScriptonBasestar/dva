//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import (
	"errors"
	"os"
)

var errRequestStoreUnsupported = errors.New("dva ci request store is unsupported on this operating system")

func flockTry(*os.File, bool) error { return errRequestStoreUnsupported }

func fileOwned(os.FileInfo) bool { return false }

func openPrivateFile(string, int) (*os.File, error) { return nil, errRequestStoreUnsupported }

func createPrivateFile(string) (*os.File, error) { return nil, errRequestStoreUnsupported }
