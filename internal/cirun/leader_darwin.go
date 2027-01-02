package cirun

import "golang.org/x/sys/unix"

// BSD sys/proc.h: accept only runnable or sleeping processes, never
// a process already exiting, stopped, or awaiting collection.
func liveLeader(pid int) bool {
	const (
		running  = 2
		sleeping = 3
		exiting  = 0x00002000
	)
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil {
		return false
	}
	p := info.Proc
	return int(p.P_pid) == pid && p.P_flag&exiting == 0 && (p.P_stat == running || p.P_stat == sleeping)
}
