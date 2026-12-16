package cirun

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestIntervalIdle(t *testing.T) {
	const data = " cpu load average\n us sy id 1m 5m 15m\n90 10 0 1 2 3\n30 10 60 1 2 3\n25 5 70 1 2 3\n"
	if idle, ok := intervalIdle(data); !ok || idle != 60 {
		t.Fatalf("idle=%d ok=%v", idle, ok)
	}
	for _, bad := range []string{data + "extra", data[:32], strings.Replace(data, "id", "us", 1), strings.Replace(data, "60", "90", 1), strings.Replace(data, "70", "-1", 1), strings.Replace(data, "1 2", "NaN 2", 1)} {
		if _, ok := intervalIdle(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestIdleObservationBudget(t *testing.T) {
	for _, tc := range []struct {
		base, available, idle, want int
		ok, called                  bool
	}{
		{5, 15, 50, 10, true, true}, {5, 7, 80, 7, true, true}, {5, 4, 80, 4, true, false},
		{5, 15, 49, 5, true, true}, {5, 15, 100, 5, false, true}, {1, 15, 80, 1, true, false},
	} {
		called := false
		got := observationBudget(context.Background(), time.Duration(tc.base)*time.Minute, time.Duration(tc.available)*time.Minute, 4, 2, func(ctx context.Context) (int, bool) {
			called = true
			if _, ok := ctx.Deadline(); !ok {
				t.Error("unbounded probe")
			}
			return tc.idle, tc.ok
		})
		if got != time.Duration(tc.want)*time.Minute || called != tc.called {
			t.Errorf("%+v got %v called=%v", tc, got, called)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := observationBudget(ctx, 5*time.Minute, 10*time.Minute, 4, 2, nil); got != 5*time.Minute {
		t.Fatal(got)
	}
}
