package cli

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
)

// surviveClosedConsole makes a write to a closed stdout or stderr pipe return
// EPIPE. Without a SIGPIPE handler Go ends the process on that write, before
// the run records its result (ISSUE-646).
//
// SIGPIPE is caught, not ignored: child processes inherit an ignored signal,
// which would change pipelines inside CI steps, while a caught one returns to
// its default on exec. Nothing reads the channel. The handler stays for the
// rest of the process because the summary, and the error Execute prints after
// the command returns, go to the same console.
var surviveClosedConsole = sync.OnceFunc(func() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
})
