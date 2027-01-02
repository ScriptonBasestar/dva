//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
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

func TestSupervisedAdmissionFrame(t *testing.T) {
	future := time.Now().Add(time.Minute).UTC()
	frame := "deadline-v2 " + future.Format(time.RFC3339Nano) + "\n"
	for _, tc := range []struct {
		name, input string
		keepOpen    bool
		valid       bool
	}{
		{"complete", frame, false, true},
		{"empty", "", false, false},
		{"missing newline", strings.TrimSpace(frame), false, false},
		{"duplicate", frame + frame, false, false},
		{"oversized", strings.Repeat("x", 96), true, false},
		{"expired", "deadline-v2 2000-01-01T00:00:00Z\n", false, false},
		{"invalid timestamp", "deadline-v2 2099-01-01T00:00:00.1234567890Z\n", false, false},
		{"missing EOF", frame, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wait, report, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer wait.Close()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Close()
			w := &WaitReporter{file: report, admission: reader}
			defer w.Close()
			w.begin()
			if _, err := io.WriteString(writer, tc.input); err != nil {
				t.Fatal(err)
			}
			if !tc.keepOpen {
				_ = writer.Close()
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			got, err := w.admit(ctx)
			if tc.valid && (err != nil || !got.Equal(future)) || !tc.valid && err == nil {
				t.Fatalf("grant %v, err %v", got, err)
			}
			if tc.name == "missing EOF" && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("missing EOF: %v", err)
			}
			data, err := io.ReadAll(wait)
			if err != nil || !regexp.MustCompile(`^wait-v1\nend-v1 [1-9][0-9]*\n$`).Match(data) {
				t.Fatalf("wait events %q: %v", data, err)
			}
		})
	}
}

func TestSupervisedAdmissionDirectExecution(t *testing.T) {
	if !pressureSupported() {
		t.Skip("managed direct execution unavailable")
	}
	for _, tc := range []struct {
		name  string
		grant time.Duration
		step  string
	}{
		{"expired", -time.Minute, `touch "$MARKER"`},
		{"approved", time.Minute, `test -z "${DVA_CI_WAIT_FD+x}${DVA_CI_ADMISSION_FD+x}" && touch "$MARKER"`},
		{"shortened", 1500 * time.Millisecond, "sleep 30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			opts := f.options("true")
			opts.ProfileName = "push"
			opts.Profile.Steps[0].Run = tc.step
			opts.Env = append(opts.Env, "DVA_CI_WAIT_FD=5", "DVA_CI_ADMISSION_FD=6", "MARKER="+f.counter)
			wait, report, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer wait.Close()
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			opts.WaitReporter = &WaitReporter{file: report, admission: reader}
			defer opts.WaitReporter.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			sent := make(chan error, 1)
			go func() {
				defer writer.Close()
				_, err := io.ReadAll(wait)
				if err == nil {
					_, err = io.WriteString(writer, "deadline-v2 "+time.Now().Add(tc.grant).Format(time.RFC3339Nano)+"\n")
				}
				sent <- err
			}()
			result, runErr := RunDirect(ctx, opts, f.request(f.root, time.Second).Key)
			opts.WaitReporter.Close()
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
			_, marker := os.Stat(f.counter)
			switch tc.name {
			case "expired":
				if runErr == nil || !os.IsNotExist(marker) || len(result.Steps) != 0 {
					t.Fatalf("expired grant: %v, marker %v, steps %+v", runErr, marker, result.Steps)
				}
			case "approved":
				if runErr != nil || marker != nil {
					t.Fatalf("approved grant: %v, marker %v", runErr, marker)
				}
			case "shortened":
				if ctx.Err() != nil || !errors.Is(runErr, context.DeadlineExceeded) || len(result.Steps) != 1 || result.Steps[0].Status != "timed_out" {
					t.Fatalf("short grant: %v, steps %+v", runErr, result.Steps)
				}
			}
		})
	}
}
