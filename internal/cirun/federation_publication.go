package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/internal/federation"
)

// An interrupted finish must be retried with exactly the same signed body.
// Never persist a credential, a private key, or the unfiltered local receipt.
var errPublication = errors.New("shared verification has no confirmed verdict")

func (f *federationRun) publicationPath(generation int64) (RequestStore, string, error) {
	state, err := stateDirectory(f.state)
	if err != nil {
		return RequestStore{}, "", err
	}
	store := RequestStore{Dir: filepath.Join(state, "federation-outbox")}
	name := fmt.Sprintf("%s-%d.finish", f.key, generation)
	return store, name, nil
}

func (f *federationRun) publish(ctx context.Context, l *federation.Lease, outcome string, payload []byte) error {
	data, err := l.Publication(outcome, payload)
	if err != nil {
		return err
	}
	store, name, err := f.publicationPath(l.Generation)
	if err != nil {
		return err
	}
	if err = store.makeDir(); err != nil {
		return err
	}
	info, err := os.Lstat(store.Dir)
	if err != nil {
		return err
	}
	if err = checkPrivateDir(info); err != nil {
		return err
	}
	if err = store.writePrivate(name, data); err != nil {
		return err
	}
	return f.sendPublication(ctx, l.Generation, filepath.Join(store.Dir, name), data)
}

func (f *federationRun) sendPublication(ctx context.Context, generation int64, path string, data []byte) error {
	if err := f.client.Publish(ctx, f.key, generation, data); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Observe first so an outbox record from a retired generation is never sent.
func (f *federationRun) observe(ctx context.Context) (*federation.Lease, error) {
	l, err := f.client.Observe(ctx, f.key)
	if err != nil || l.Generation == 0 || l.State == "pending" {
		return l, err
	}
	store, name, err := f.publicationPath(l.Generation)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(store.Dir, name)
	file, err := openPrivateFile(path, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, 512<<10))
	err = errors.Join(err, file.Close())
	if err != nil {
		return nil, err
	}
	if err = f.sendPublication(ctx, l.Generation, path, data); err != nil {
		return nil, err
	}
	return f.client.Observe(ctx, f.key)
}
