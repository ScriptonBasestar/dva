//go:build darwin || linux

package cirun

import (
	"bytes"
	"context"
	"golang.org/x/sys/unix"
	"os/exec"
	"runtime"
)

// Linux exposes POSIX ACLs through the xattr list. On macOS provenance is
// set by the OS even on fresh checkouts; never carry user-defined attributes.
func plainCheckoutPath(path string) bool {
	var buf [256]byte
	n, err := unix.Llistxattr(path, buf[:])
	return err == nil && (n == 0 || (runtime.GOOS == "darwin" && string(buf[:n]) == "com.apple.provenance\x00"))
}

// Darwin ACLs are not xattrs. BSD ls -e emits extra records for ACL
// entries. Use absolute paths, physical links and a fixed locale; any
// diagnostic, unexpected record count or unavailable tool is a miss.
func plainCheckoutACL(ctx context.Context, paths []string) bool {
	if runtime.GOOS != "darwin" {
		return true
	}
	for len(paths) > 0 {
		size := min(128, len(paths))
		cmd := exec.CommandContext(ctx, "/bin/ls", append([]string{"-ldneP"}, paths[:size]...)...)
		cmd.Env = []string{"LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil || stderr.Len() != 0 || bytes.Count(out, []byte{'\n'}) != size {
			return false
		}
		paths = paths[size:]
	}
	return true
}
