//go:build !darwin && !linux

package cirun

func liveLeader(int) bool { return false }
