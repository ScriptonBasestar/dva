//go:build !linux && !darwin

package cirun

import (
	"context"
	"errors"
)

func sampleDevicePressure(context.Context) (devicePressureSample, error) {
	return devicePressureSample{}, errors.New("unsupported host platform")
}
