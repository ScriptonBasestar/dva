//go:build !darwin || !cgo

package resourceadmission

const intervalSupported = false

func groupCPU(int) map[processKey]float64 { return nil }
