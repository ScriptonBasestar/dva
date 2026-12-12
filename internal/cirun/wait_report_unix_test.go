//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"io"
	"os"
	"regexp"
	"testing"
)

func TestWaitReporterEmitsOneInterval(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	reporter := &WaitReporter{file: w}
	reporter.begin()
	reporter.end()
	reporter.end()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^wait-v1\nend-v1 [1-9][0-9]*\n$`).Match(data) {
		t.Fatalf("%q", data)
	}
}

func TestWaitReporterRejectsNonPipes(t *testing.T) {
	regular, err := os.CreateTemp(t.TempDir(), "regular")
	if err != nil {
		t.Fatal(err)
	}
	defer regular.Close()
	if isWaitPipe(int(regular.Fd())) {
		t.Fatal("accepted a regular file")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	if !isWaitPipe(int(w.Fd())) {
		t.Fatal("rejected a pipe")
	}
	if isWaitPipe(-1) {
		t.Fatal("accepted an invalid descriptor")
	}
}
