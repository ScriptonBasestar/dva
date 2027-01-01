package tracker

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// failingAdapter ends every operation with the error of fail and counts the attempts.
type failingAdapter struct {
	attempts int
	fail     func(ctx context.Context) error
}

func (f *failingAdapter) end(ctx context.Context) error {
	f.attempts++
	return f.fail(ctx)
}

func (f *failingAdapter) Check(ctx context.Context, _ Request) (CheckResult, error) {
	return CheckResult{}, f.end(ctx)
}

func (f *failingAdapter) Find(ctx context.Context, _ Request) ([]RemoteItem, error) {
	return nil, f.end(ctx)
}

func (f *failingAdapter) Create(ctx context.Context, _ Request) (RemoteItem, error) {
	return RemoteItem{}, f.end(ctx)
}

func (f *failingAdapter) Comment(ctx context.Context, _ Request) (RemoteItem, error) {
	return RemoteItem{}, f.end(ctx)
}

func (f *failingAdapter) Reopen(ctx context.Context, _ Request) (RemoteItem, error) {
	return RemoteItem{}, f.end(ctx)
}

func (f *failingAdapter) Status(ctx context.Context, _ Request) (RemoteItem, error) {
	return RemoteItem{}, f.end(ctx)
}

// clientOperations calls each operation the way the engine does. Only a read may be repeated.
var clientOperations = map[Operation]struct {
	read bool
	call func(ctx context.Context, c *Client) error
}{
	OperationCheck: {true, func(ctx context.Context, c *Client) error {
		_, err := c.Check(ctx, "acme-api")
		return err
	}},
	OperationFind: {true, func(ctx context.Context, c *Client) error {
		_, err := c.Find(ctx, engineItem(), "")
		return err
	}},
	OperationStatus: {true, func(ctx context.Context, c *Client) error {
		_, err := c.Status(ctx, engineItem(), "5")
		return err
	}},
	OperationCreate: {false, func(ctx context.Context, c *Client) error {
		_, err := c.create(ctx, engineItem().Request(OperationCreate, ""))
		return err
	}},
	OperationComment: {false, func(ctx context.Context, c *Client) error {
		_, err := c.comment(ctx, engineItem(), "5")
		return err
	}},
	OperationReopen: {false, func(ctx context.Context, c *Client) error {
		item, err := c.reopen(ctx, engineItem(), "5")
		if err != nil && item.ID != "" {
			return fmt.Errorf("a failed reopen returned item %q", item.ID)
		}
		return err
	}},
}

func failingClient(f *failingAdapter, timeout time.Duration) *Client {
	client := NewClient(f, NewRedactor([]string{testSecret}, Paths{}, false), timeout)
	client.retryPause = 0
	return client
}

func TestOnlyReadsRetryOnceOnTransientKinds(t *testing.T) {
	for operation, test := range clientOperations {
		for _, kind := range []ErrorKind{KindAuth, KindNotFound, KindRateLimited, KindUnavailable, KindProtocol, KindInvalid} {
			t.Run(string(operation)+" "+string(kind), func(t *testing.T) {
				f := &failingAdapter{fail: func(context.Context) error { return Errorf(kind, "refused") }}
				err := test.call(t.Context(), failingClient(f, 0))
				if err == nil || asError(err).Kind != kind {
					t.Errorf("error = %v, want kind %s", err, kind)
				}
				want := 1
				if test.read && (kind == KindRateLimited || kind == KindUnavailable) {
					want = 2
				}
				if f.attempts != want {
					t.Errorf("%d attempts, want %d", f.attempts, want)
				}
			})
		}
	}
}

// The adapter answers only when its context ends, so the short limit is always the one reached.
func TestEveryOperationHonoursItsTimeout(t *testing.T) {
	for operation, test := range clientOperations {
		t.Run(string(operation), func(t *testing.T) {
			f := &failingAdapter{fail: func(ctx context.Context) error {
				if _, ok := ctx.Deadline(); !ok {
					return Errorf(KindInvalid, "the operation has no deadline")
				}
				<-ctx.Done()
				return ctx.Err()
			}}
			err := test.call(t.Context(), failingClient(f, time.Millisecond))
			if err == nil || asError(err).Kind != KindUnavailable || !strings.Contains(err.Error(), "no answer within 1ms") {
				t.Errorf("error = %v", err)
			}
			want := 1
			if test.read {
				want = 2
			}
			if f.attempts != want {
				t.Errorf("%d attempts, want %d", f.attempts, want)
			}
		})
	}
}

// find missed an open item, and create returned it. The default on_open policy comments on it.
func TestExistingOpenItemGetsAComment(t *testing.T) {
	existing := remote("5", StateOpen, 1)
	existing.Existing = true
	f := &fakeAdapter{
		items:  []RemoteItem{existing},
		onFind: func(int) ([]RemoteItem, error) { return nil, nil },
		onMake: func(int) (RemoteItem, error) { return existing, nil },
	}
	result := send(t, f, Policy{})
	if result.Outcome != OutcomeCommented || result.ID != "5" || result.Err != nil {
		t.Errorf("result = %+v", result)
	}
	if calls := strings.Join(f.calls, " "); calls != "check find create comment" {
		t.Errorf("calls = %q", calls)
	}
}
