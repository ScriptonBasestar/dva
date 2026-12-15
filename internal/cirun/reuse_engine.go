package cirun

import (
	"os"
	"runtime"
	"sync"
)

// An atomic install replaces a directory entry, not this process's code.
// Bind the engine before admission or queue waits. Only the engine is pinned:
// tools (including an explicitly declared dva), shell and inputs are remeasured.
var reuseEngineHash = processEngineHash()

func processEngineHash() func() (string, error) {
	if runtime.GOOS == "linux" {
		// The kernel keeps this bound to the loaded image even after unlink.
		return sync.OnceValues(func() (string, error) { return hashPath("/proc/self/exe") })
	}
	path, err := os.Executable()
	if err != nil {
		return func() (string, error) { return "", err }
	}
	return pinEngine(path)
}

func pinEngine(path string) func() (string, error) {
	// Keep one descriptor until first use (or process exit for non-reuse
	// commands). Defer the full binary read so unrelated CLI calls stay cheap.
	f, err := os.Open(path)
	return sync.OnceValues(func() (string, error) {
		if err != nil {
			return "", err
		}
		return hashAndClose(f)
	})
}
