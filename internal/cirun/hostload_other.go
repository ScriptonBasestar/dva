//go:build !darwin && !linux

package cirun

import "errors"

// readHostLoad has no reader here, so no start condition is ever met.
func readHostLoad() (float64, int64, error) {
	return 0, 0, errors.New("host load reading is unsupported on this platform")
}
