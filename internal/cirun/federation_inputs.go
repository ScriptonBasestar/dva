package cirun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// federatedInputs is an immutable snapshot of inputs outside the Git tree.
// An ignored env_file can change even when HEAD and every tracked byte match.
type federatedInputs struct {
	top   string
	files []RequestEnvFile
}

func pinFederatedInputs(ctx context.Context, o Options, source *KeySource, rec *QueueRequestRecord, k *RequestKey) (federatedInputs, error) {
	var snap federatedInputs
	base, _ := lookupCIEnvironment(o.Env, "DVA_BASE")
	if rec != nil && base != rec.Base {
		return snap, errors.New("shared queue requires the effective DVA_BASE to match the explicit --base")
	}
	if base != "" {
		// Symbolic refs are mutable between admission and execution. Accept only
		// the exact commit that the steps themselves will see.
		resolved, err := gitOutput(ctx, o.Root, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
		if err != nil || strings.TrimSpace(string(resolved)) != base {
			return snap, errors.New("shared verification requires DVA_BASE to be a full immutable commit ID")
		}
	}
	k.Base = base
	if rec != nil {
		snap.top = rec.Top
		snap.files = append([]RequestEnvFile(nil), rec.EnvFiles...)
	} else {
		_, top, _, err := KeyLocation(ctx, o.Root)
		if err != nil {
			return snap, err
		}
		snap.top = top
		if source == nil || len(source.EnvFiles) != len(k.EnvFiles) {
			return snap, errors.New("incomplete shared environment inputs")
		}
		for i, loc := range source.EnvFiles {
			v := k.EnvFiles[i]
			snap.files = append(snap.files, RequestEnvFile{Path: loc.Path, Location: v.Location, Present: v.Present, Digest: v.Digest})
		}
	}
	return snap, snap.check()
}

func (s federatedInputs) check() error {
	for _, want := range s.files {
		info, err := os.Stat(want.Path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && !info.Mode().IsRegular() {
			return errors.New("shared environment input is not a regular file")
		}
		got, err := measureEnvFile(s.top, want.Path, err == nil)
		if err != nil {
			return err
		}
		if got.Location != want.Location || got.Present != want.Present || got.Digest != want.Digest {
			return fmt.Errorf("shared env_file changed: %s", want.Location)
		}
	}
	return nil
}
