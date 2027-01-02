//go:build freebsd || netbsd || openbsd

package cirun

func liveLeader(int) bool { return false }
