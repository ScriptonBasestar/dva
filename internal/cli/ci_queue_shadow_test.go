//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/spf13/cobra"
)

func TestQueueShadowReadOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	var err error
	data := captureStdout(t, func() { err = runQueueShadow(&cobra.Command{Use: "shadow"}) })
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeDocument(t, data)
	if doc["schema"] != "dva-queue-shadow/1" || len(doc["requests"].([]any)) != 0 {
		t.Fatal(data)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created store: %v", err)
	}
}
