package resourceadmission

import (
	"context"
	"testing"
	"time"
)

func TestExclusiveLightStage(t *testing.T) {
	withCPUs(t, 20)
	dir, p := shareDir(t), sharePolicy()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	lease, err := AcquireShare(ctx, dir, p, "test", "heavy", "background", Share{Pool: QueuePool, Cores: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.Complete(ctx); err != nil {
			t.Error(err)
		}
	}()
	if err := lease.CheckLightStage(ctx, p, "test", 1); err != nil {
		t.Fatal(err)
	}
	if lease.CheckLightStage(ctx, p, "different", 1) == nil || lease.CheckLightStage(ctx, p, "test", 3) == nil {
		t.Fatal("invalid stage")
	}
	if err := lease.BeginLaunch(ctx); err != nil {
		t.Fatal(err)
	}
	if lease.CheckLightStage(ctx, p, "test", 1) == nil {
		t.Fatal("launch in progress")
	}
	if err := lease.EndLaunch(ctx); err != nil {
		t.Fatal(err)
	}
}
