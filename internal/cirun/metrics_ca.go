package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// maxMetricsCA leaves room for a full system bundle, which is a few hundred KiB.
const maxMetricsCA = 1 << 20

// Test seam: no local file can stand in for one on an unreachable mount.
var openMetricsCA = os.Open

// readMetricsCA gives up when ctx ends. Links are followed, since certificate stores use them.
func readMetricsCA(ctx context.Context, path string) ([]byte, error) {
	data, err := callWithin(ctx, 0, func() ([]byte, error) {
		// Opening a pipe waits for a writer, so the type is checked first.
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("must be a regular file")
		}
		f, err := openMetricsCA(path)
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, maxMetricsCA+1))
		if err = errors.Join(err, f.Close()); err != nil {
			return nil, err
		}
		if len(data) > maxMetricsCA {
			return nil, errors.New("must be at most 1 MiB")
		}
		return data, nil
	})
	if err != nil {
		return nil, fmt.Errorf("read ca_file %s: %w", path, err)
	}
	return data, nil
}

// callWithin returns at most grace after ctx ends, even if call does not: no file call takes a
// context, and one on an unreachable network mount can block for good. The abandoned call ends
// with the process.
func callWithin[T any](ctx context.Context, grace time.Duration, call func() (T, error)) (T, error) {
	type outcome struct {
		value T
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		value, err := call()
		done <- outcome{value, err}
	}()
	select {
	case got := <-done:
		return got.value, got.err
	case <-ctx.Done():
	}
	select {
	case got := <-done:
		return got.value, got.err
	case <-time.After(grace):
		var none T
		return none, fmt.Errorf("gave up on a file that does not answer: %w", ctx.Err())
	}
}
