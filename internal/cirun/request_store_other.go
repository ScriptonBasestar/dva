//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import (
	"errors"
	"os"
)

var errRequestStoreUnsupported = errors.New("dva ci request store is unsupported on this operating system")

// requestStoreSupported names the platform gap before any directory check, so
// an unsupported host reports errRequestStoreUnsupported rather than a
// misleading ownership or mode failure.
func requestStoreSupported() error { return errRequestStoreUnsupported }

func flockTry(*os.File, bool) error { return errRequestStoreUnsupported }

func fileOwned(os.FileInfo) bool { return false }

func openPrivateFile(string, int) (*os.File, error) { return nil, errRequestStoreUnsupported }

func createPrivateFile(string) (*os.File, error) { return nil, errRequestStoreUnsupported }

func truncatePrivateFile(string) (*os.File, error) { return nil, errRequestStoreUnsupported }
