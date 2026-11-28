// Package procgroup owns the process-group termination sequence that DVA uses
// whenever a deadline or cancellation ends a command it supervises: graceful
// TERM to the whole group, a short grace, KILL, and a final sweep of the group.
// CI steps and DVA_DEADLINE-supervised commands share this one sequence.
package procgroup

import "time"

// TerminateGrace is the interval between the group TERM and the forced KILL.
// It is cleanup time after the deadline, not extra work time.
const TerminateGrace = 750 * time.Millisecond
