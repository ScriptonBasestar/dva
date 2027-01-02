package cirun

import (
	"os"
	"strconv"
	"strings"
)

// /proc/PID/stat field 2 can contain spaces and parentheses. Field 3
// is the task state and field 9 contains PF_EXITING (linux/sched.h).
func liveLeader(pid int) bool {
	id := strconv.Itoa(pid)
	data, err := os.ReadFile("/proc/" + id + "/stat")
	if err != nil {
		return false
	}
	stat := string(data)
	end := strings.LastIndex(stat, ") ")
	if end < 0 || !strings.HasPrefix(stat, id+" (") {
		return false
	}
	fields := strings.Fields(stat[end+2:])
	if len(fields) < 7 {
		return false
	}
	const exiting = 0x00000004
	flags, err := strconv.ParseUint(fields[6], 10, 64)
	return err == nil && flags&exiting == 0 && (fields[0] == "R" || fields[0] == "S" || fields[0] == "D")
}
