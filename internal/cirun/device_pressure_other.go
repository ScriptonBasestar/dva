//go:build !linux && !darwin

package cirun

import (
	"context"
	"errors"
)

func sampleDevicePressure(context.Context) (devicePressureSample, error) {
	return devicePressureSample{}, errors.New("unsupported host platform")
}

func readMemoryPressure() (int, error) { return 0, errors.New("memory pressure unavailable") }
