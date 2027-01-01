package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// maxMetricsCA leaves room for a full system bundle, which is a few hundred KiB.
const maxMetricsCA = 1 << 20

// readMetricsCA gives up when ctx ends. Links are followed, since certificate stores use them.
func readMetricsCA(ctx context.Context, path string) ([]byte, error) {
	data, err := readWithin(ctx, func() ([]byte, error) {
		// Opening a pipe waits for a writer, so the type is checked first.
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("must be a regular file")
		}
		f, err := os.Open(path)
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

// readWithin returns when ctx ends even if read does not: no file call takes a context, and
// one on an unreachable network mount can block for good. The abandoned read ends with the
// process.
func readWithin(ctx context.Context, read func() ([]byte, error)) ([]byte, error) {
	type outcome struct {
		data []byte
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		data, err := read()
		done <- outcome{data, err}
	}()
	select {
	case got := <-done:
		return got.data, got.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
