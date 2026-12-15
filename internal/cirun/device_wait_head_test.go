//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDirectWaitStopsOnlyForConfirmedHeadChange(t *testing.T) {
	for _, name := range []string{"dev", "commit"} {
		t.Run(name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			opts := f.options("true")
			opts.ProfileName = name
			head, err := gitStdout(t.Context(), f.root, "rev-parse", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			w := directWait{root: f.root, head: strings.TrimSpace(string(head))}
			w.start(t.Context(), time.Minute, opts)
			defer w.stop()
			w.checkHead()
			if w.ctx.Err() != nil {
				t.Fatal("unchanged candidate canceled")
			}
			if err := runGit(f.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "move"); err != nil {
				t.Fatal(err)
			}
			w.checkHead()
			if w.ctx.Err() != context.Canceled {
				t.Fatalf("wait still active: %v", w.ctx.Err())
			}
			for _, cause := range []error{w.ctx.Err(), context.Cause(w.ctx)} {
				r := Report{}
				got := cause
				w.classify(t.Context(), &r, &got)
				if r.Status != "canceled" || !errors.Is(got, context.Canceled) || !errors.Is(got, w.moved) || errors.Is(got, ErrSuperseded) != (name == "dev") || errors.Is(got, ErrDirectWait) {
					t.Fatalf("status=%q error=%v", r.Status, got)
				}
			}
		})
	}
}

func TestDirectWaitUnreadableHeadDoesNotSupersede(t *testing.T) {
	w := directWait{root: t.TempDir() + "/missing", head: strings.Repeat("a", 40)}
	w.start(t.Context(), time.Minute, Options{ProfileName: "dev"})
	defer w.stop()
	w.checkHead()
	if w.ctx.Err() != nil {
		t.Fatal(context.Cause(w.ctx))
	}
}
