package federation

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeS3Store(t *testing.T, script string) S3Store {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake AWS CLI requires a POSIX shell")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "fake aws")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	return S3Store{AWSCLI: path, Endpoint: "https://store.example.invalid:8443", Bucket: "ci-receipts"}
}

func TestS3StoreStreamsReceipt(t *testing.T) {
	key := strings.Repeat("a", 64)
	t.Setenv("FAKE_OBJECT", "s3://ci-receipts/dva/receipts/v1/"+key)
	store := fakeS3Store(t, `
test "$#" -eq 9
test "$1 $2" = "s3 cp"
test "$5 $6" = "--endpoint-url https://store.example.invalid:8443"
test "$7 $8 $9" = "--only-show-errors --no-cli-pager --no-cli-auto-prompt"
test "$PWD" = "${0%/*}"
if [ "$3" = "-" ]; then
  test "$4" = "$FAKE_OBJECT"
  /bin/cat > receipt
else
  test "$3" = "$FAKE_OBJECT"
  test "$4" = "-"
  /bin/cat receipt
fi
`)
	encoded := strings.Repeat("A", maxReceipt)
	if err := store.Put(t.Context(), key, encoded); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(t.Context(), key)
	if err != nil || got != encoded {
		t.Fatalf("round trip length %d, error %v", len(got), err)
	}
}

func TestS3StoreRejectsInvalidConfiguration(t *testing.T) {
	store := fakeS3Store(t, "exit 0")
	for _, endpoint := range []string{
		"http://store.example.invalid", "https://", "https://user@store.example.invalid",
		"https://store.example.invalid/?x", "https://store.example.invalid/#", "https://store.example.invalid/prefix",
	} {
		bad := store
		bad.Endpoint = endpoint
		if bad.Validate() == nil {
			t.Errorf("accepted endpoint %q", endpoint)
		}
	}
	for _, bucket := range []string{"ab", "../bucket", "a..b", "127.0.0.1", "bad/name", "UPPER", strings.Repeat("a", 64)} {
		bad := store
		bad.Bucket = bucket
		if bad.Validate() == nil {
			t.Errorf("accepted bucket %q", bucket)
		}
	}
	for _, path := range []string{"aws", filepath.Dir(store.AWSCLI), store.AWSCLI + ".missing"} {
		bad := store
		bad.AWSCLI = path
		if bad.Validate() == nil {
			t.Errorf("accepted CLI path %q", path)
		}
	}
}

func TestS3StoreRejectsInvalidInputs(t *testing.T) {
	store := fakeS3Store(t, "printf ok")
	for _, key := range []string{"", strings.Repeat("a", 63), strings.Repeat("A", 64), "../" + strings.Repeat("f", 61)} {
		if _, err := store.Get(t.Context(), key); err == nil {
			t.Errorf("accepted key %q", key)
		}
	}
	for _, encoded := range []string{"", strings.Repeat("a", maxReceipt+1)} {
		if err := store.Put(t.Context(), strings.Repeat("a", 64), encoded); err == nil {
			t.Errorf("accepted receipt of size %d", len(encoded))
		}
	}
}

func TestS3StoreRejectsUnsafeOutput(t *testing.T) {
	key := strings.Repeat("a", 64)
	for _, script := range []string{"exit 0", "printf private; printf private >&2; exit 1", "/bin/cat receipt"} {
		store := fakeS3Store(t, script)
		if err := os.WriteFile(filepath.Join(filepath.Dir(store.AWSCLI), "receipt"), make([]byte, maxReceipt+1), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := store.Get(t.Context(), key)
		if got != "" || err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("unexpected output length %d or error %v", len(got), err)
		}
	}
}

func TestS3StoreHonorsCanceledContext(t *testing.T) {
	store := fakeS3Store(t, "printf ok")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := store.Get(ctx, strings.Repeat("a", 64)); err == nil {
		t.Fatal("accepted a canceled transfer")
	}
}
