//go:build !darwin || !cgo

package resourceadmission

const intervalSupported = false

func groupCPU(int) (map[processKey]float64, int) { return nil, 0 }
