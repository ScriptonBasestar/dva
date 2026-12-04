//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package ciretry

import (
	"errors"
	"os"
)

func acquireLock(string) (*os.File, error) { return nil, errors.New("retry locking unavailable") }
func readPrivateJSON(string, any) error    { return errors.New("retry records unavailable") }
func writePrivateJSON(string, any) error   { return errors.New("retry records unavailable") }
