package cirun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	// A step can replace inherited DVA_BASE after admission. Never equate
	// that mutable comparison with the pinned profile-level input.
	for _, step := range o.Profile.Steps {
		if _, set := step.Environment["DVA_BASE"]; set {
			return snap, errors.New("shared verification does not allow step-level DVA_BASE overrides")
		}
	}
	// Sibling preparation exists only in the isolated drain. The root
	// fingerprint cannot certify what a direct run read from sibling trees.
	if _, err := os.Lstat(filepath.Join(o.Root, inputLock)); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return snap, err
		}
		return snap, errors.New("shared verification cannot attest to sibling checkouts declared by ci-inputs.json")
	}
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
			if loc.Present != v.Present || loc.ParsedDigest != v.Digest || (loc.Present && loc.ParsedDigest == "") {
				return snap, errors.New("shared env_file changed since parsing")
			}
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
