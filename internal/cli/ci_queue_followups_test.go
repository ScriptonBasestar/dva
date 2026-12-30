//go:build darwin || linux

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueueListFollowups(t *testing.T) {
	root := t.TempDir()
	initGitRepo(t, root)
	t.Chdir(root)
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	common, err := filepath.EvalSymlinks(filepath.Join(root, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	writeStoreRecord(t, dir, cirun.QueueRequestRecord{
		Version: 1, ID: testRequestID, UID: os.Getuid(), State: cirun.RequestPending,
		CommonDir: common, Root: "/private/removed", Top: "/private/removed", RelPath: ".",
		Profile: "full", Head: strings.Repeat("a", 40), RequestedAt: time.Unix(1, 0).UTC(),
	})
	list, _, err := ciQueueCmd.Find([]string{"list"})
	if err != nil {
		t.Fatal(err)
	}
	flag := list.Flags().Lookup("followups")
	if flag == nil {
		t.Fatal("--followups is missing")
	}
	if err := flag.Value.Set("true"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := flag.Value.Set("false"); err != nil {
			t.Error(err)
		}
	})
	data := captureStdout(t, func() { err = list.RunE(list, nil) })
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeDocument(t, data)
	rows := doc["requests"].([]any)
	if doc["schema_version"] != 1.0 || len(doc) != 2 || len(rows) != 1 {
		t.Fatalf("unexpected document: %s", data)
	}
	row := rows[0].(map[string]any)
	if len(row) != 7 || row["request_id"] != testRequestID || row["profile"] != "full" ||
		row["state"] != "pending" || row["outcome"] != "" || row["head"] != strings.Repeat("a", 40) ||
		row["requested_at"] != "1970-01-01T00:00:01Z" || len(row["binding"].(string)) != 64 {
		t.Fatalf("unexpected projection: %s", data)
	}
	jsonOutput = false
	if err := list.RunE(list, nil); err == nil {
		t.Fatal("text mode accepted")
	}
	jsonOutput = true
	oldAll := ciQueueAll
	t.Cleanup(func() { ciQueueAll = oldAll })
	ciQueueAll = true
	if err := list.RunE(list, nil); err == nil {
		t.Fatal("mixed list modes accepted")
	}
}
