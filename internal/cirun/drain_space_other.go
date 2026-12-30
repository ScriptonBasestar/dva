//go:build !linux && !darwin

package cirun

import "errors"

func queueSpace(string) (uint64, error) {
	return 0, errors.New("queue disk probe unavailable")
}
