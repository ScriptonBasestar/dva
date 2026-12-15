//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import "os"

func openJUnit(*os.Root, string) (*os.File, error) { return nil, os.ErrInvalid }
