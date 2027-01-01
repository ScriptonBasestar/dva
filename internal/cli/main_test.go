package cli

import (
	"os"
	"testing"

	"github.com/spf13/cobra"
)

func TestMain(m *testing.M) {
	// Commands under test must not send the developer's own runs to their metrics store.
	exportAfterRun = func(*cobra.Command) {}
	os.Exit(m.Run())
}
