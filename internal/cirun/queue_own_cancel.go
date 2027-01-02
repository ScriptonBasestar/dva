package cirun

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
)

// Session labels narrow UID ownership, not an authentication boundary.
// Keep submission diagnostics and their overrides out of this decision.
func localCancelSession(key string) string {
	id, agent := os.Getenv("CODEX_THREAD_ID"), "codex"
	if claude := os.Getenv("CLAUDE_SESSION_ID"); claude != "" {
		if id != "" || os.Getenv("CLAUDECODE") != "1" {
			return ""
		}
		id, agent = claude, "claude"
	}
	if id == "" || len(id) > 256 || strings.TrimSpace(id) != id || os.Getenv("CI") != "" {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte("dva-own-cancel:v1\x00"+agent+"\x00"+id+"\x00"+key)))
}

func (r QueueRequestRecord) ownedPending() bool {
	// Purpose governs verification, not ownership. A successor may carry
	// another session's work even when it has no direct joins.
	return r.CancelSession != "" && r.CancelSession == localCancelSession(r.Key) &&
		r.State == RequestPending && r.LeaseClaim == "" && r.InterruptBy == "" &&
		r.Executor == "" && r.FederationScope == "" && r.LiveJoins != nil && *r.LiveJoins == 0 &&
		r.FirstQueuedAt.IsZero() && !r.CoverageBaseBound && r.ContinuesFailure == ""
}
