package resourceadmission

import (
	"strconv"
	"strings"
)

// GoFlags bounds package parallelism without splitting quoted flag values
// such as '-ldflags=-s -p=8'. Only quotes opening a field delimit it in
// GOFLAGS. Keep the original bytes of all unrelated fields and separators.
// A malformed flag remains a Go error. Never turn it into a successful run.
func GoFlags(raw string, limit int) (string, int) {
	const space = " \t\n\r"
	var out strings.Builder
	last, jobs := 0, 0
	for pos := 0; pos < len(raw); {
		if strings.IndexByte(space, raw[pos]) >= 0 {
			pos++
			continue
		}
		start, end := pos, len(raw)
		if q := raw[pos]; q == '\'' || q == '"' {
			start++
			n := strings.IndexByte(raw[start:], q)
			if n < 0 {
				return raw, 0
			}
			end = start + n
			pos = end + 1
		} else {
			if n := strings.IndexAny(raw[pos:], space); n >= 0 {
				end = pos + n
			}
			pos = end
		}
		flag := raw[start:end]
		if !strings.HasPrefix(flag, "-p=") && !strings.HasPrefix(flag, "--p=") {
			continue
		}
		_, value, _ := strings.Cut(flag, "=")
		n, err := strconv.ParseInt(value, 0, strconv.IntSize)
		if err != nil || n < 1 {
			jobs = 0
			continue
		}
		jobs = int(n)
		if limit > 0 && jobs > limit {
			jobs = limit
			out.WriteString(raw[last : end-len(value)])
			out.WriteString(strconv.Itoa(limit))
			last = end
		}
	}
	if last == 0 {
		return raw, jobs
	}
	out.WriteString(raw[last:])
	return out.String(), jobs
}
