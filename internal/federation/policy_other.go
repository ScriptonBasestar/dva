//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package federation

import (
	"errors"
	"os"
)

func openOperatorFile(string) (*os.File, error) {
	return nil, errors.New("federation operator file ownership checks are unsupported on this platform")
}
