//go:build !darwin || !cgo

package resourceadmission

const intervalSupported = false

func groupCPU(int, *[]processKey) (map[processKey]float64, int) { return nil, 0 }

func markedChild(int, processKey) bool { return false }
