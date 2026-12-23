package outrelay

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

type gate struct {
	bytes.Buffer
	release chan struct{}
}

func (g *gate) Write(p []byte) (int, error) {
	<-g.release
	return g.Buffer.Write(p)
}

func TestWriteDoesNotWaitForAStalledDestination(t *testing.T) {
	out := &gate{release: make(chan struct{})}
	r := New(out)
	buf := []byte("one\n")
	// Each Write returns while the destination accepts nothing. Reusing the
	// buffer, as io.Copy does, must not change what was queued.
	for _, line := range []string{"one\n", "two\n", "six\n"} {
		copy(buf, line)
		if n, err := r.Write(buf); n != len(buf) || err != nil {
			t.Fatalf("Write() = %d, %v", n, err)
		}
	}
	close(out.release)
	for range 2 {
		if err := r.Finish(); err != nil {
			t.Fatal(err)
		}
	}
	if got := out.String(); got != "one\ntwo\nsix\n" {
		t.Fatalf("destination got %q", got)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestDestinationErrorIsReportedOnlyByFinish(t *testing.T) {
	broken := errors.New("console gone")
	for _, tc := range []struct {
		name string
		out  writerFunc
		want error
	}{
		{"error", func([]byte) (int, error) { return 0, broken }, broken},
		{"short write", func(p []byte) (int, error) { return len(p) - 1, nil }, io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := New(tc.out)
			for range 3 {
				if n, err := r.Write([]byte("x")); n != 1 || err != nil {
					t.Fatalf("Write() = %d, %v", n, err)
				}
			}
			if err := r.Finish(); !errors.Is(err, tc.want) {
				t.Fatalf("Finish() = %v, want %v", err, tc.want)
			}
		})
	}
}
