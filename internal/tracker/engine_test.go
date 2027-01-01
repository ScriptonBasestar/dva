package tracker

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeAdapter answers from its items. Each hook replaces the answer of one operation.
type fakeAdapter struct {
	items   []RemoteItem
	check   CheckResult
	calls   []string
	keys    []string
	bodies  []string
	onFind  func(n int) ([]RemoteItem, error)
	onMake  func(n int) (RemoteItem, error)
	onWrite error // comment and reopen
	onCheck func(ctx context.Context, n int) error
}

func (f *fakeAdapter) count(operation Operation) int {
	n := 0
	for _, call := range f.calls {
		if call == string(operation) {
			n++
		}
	}
	return n
}

func (f *fakeAdapter) called(request Request) int {
	f.calls = append(f.calls, string(request.Operation))
	return f.count(request.Operation)
}

func (f *fakeAdapter) Check(ctx context.Context, request Request) (CheckResult, error) {
	n := f.called(request)
	if f.onCheck != nil {
		if err := f.onCheck(ctx, n); err != nil {
			return CheckResult{}, err
		}
	}
	return f.check, nil
}

func (f *fakeAdapter) Find(_ context.Context, request Request) ([]RemoteItem, error) {
	n := f.called(request)
	if f.onFind != nil {
		return f.onFind(n)
	}
	return slices.Clone(f.items), nil
}

func (f *fakeAdapter) Create(_ context.Context, request Request) (RemoteItem, error) {
	n := f.called(request)
	f.keys = append(f.keys, *request.IdempotencyKey)
	f.bodies = append(f.bodies, *request.Body)
	if f.onMake != nil {
		return f.onMake(n)
	}
	item := remote("100", StateOpen, 9)
	f.items = append(f.items, item)
	return item, nil
}

func (f *fakeAdapter) write(request Request) (RemoteItem, error) {
	f.called(request)
	if f.onWrite != nil {
		return RemoteItem{}, f.onWrite
	}
	for i := range f.items {
		if f.items[i].ID == *request.ID {
			if request.Operation == OperationReopen {
				f.items[i].State = StateOpen
			}
			return f.items[i], nil
		}
	}
	return RemoteItem{}, Errorf(KindNotFound, "no such item")
}

func (f *fakeAdapter) Comment(_ context.Context, request Request) (RemoteItem, error) {
	return f.write(request)
}

func (f *fakeAdapter) Reopen(_ context.Context, request Request) (RemoteItem, error) {
	return f.write(request)
}

func (f *fakeAdapter) Status(_ context.Context, request Request) (RemoteItem, error) {
	return f.write(request)
}

func engineItem() Item { return testRenderer(Options{}).Render(ciProblem()) }

// remote returns an item of engineItem. Day 0 means that the tracker gave no date.
func remote(id string, state State, day int) RemoteItem {
	item := RemoteItem{ID: id, URL: "https://tracker.example/" + id, State: state, Fingerprint: engineItem().Fingerprint}
	if day > 0 {
		item.CreatedAt = time.Date(2026, 9, day, 0, 0, 0, 0, time.UTC)
	}
	return item
}

func testClient(f *fakeAdapter) *Client {
	if reflect.ValueOf(f.check).IsZero() {
		f.check = CheckResult{FindStates: FindStatesAll, FindConsistency: ConsistencyImmediate, HasStatus: true}
	}
	client := NewClient(f, NewRedactor([]string{testSecret}, Paths{}, false), 0)
	client.retryPause = 0
	return client
}

func send(t *testing.T, f *fakeAdapter, policy Policy) Result {
	t.Helper()
	results, _ := Send(t.Context(), testClient(f), policy, "acme-api", []Item{engineItem()})
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	return results[0]
}

func TestDedupeTable(t *testing.T) {
	open, closed := remote("2", StateOpen, 1), remote("1", StateClosed, 1)
	several := []RemoteItem{remote("12", StateOpen, 3), remote("3", StateOpen, 2), closed}
	for _, silent := range []bool{false, true} {
		for _, reopen := range []bool{false, true} {
			onOpen, openCalls := OutcomeCommented, "check find comment"
			if silent {
				onOpen, openCalls = OutcomeUnchanged, "check find"
			}
			onClosed, closedID, closedCalls := OutcomeCreated, "100", "check find create find"
			if reopen {
				onClosed, closedID, closedCalls = OutcomeReopened, "1", "check find reopen comment"
			}
			for name, test := range map[string]struct {
				items   []RemoteItem
				outcome Outcome
				id      string
				calls   string
				warning string
			}{
				"none":         {nil, OutcomeCreated, "100", "check find create find", ""},
				"one open":     {[]RemoteItem{closed, open}, onOpen, "2", openCalls, ""},
				"several open": {several, onOpen, "3", openCalls, "the others are 12"},
				"closed only":  {[]RemoteItem{closed}, onClosed, closedID, closedCalls, ""},
			} {
				t.Run(fmt.Sprintf("%s silent=%t reopen=%t", name, silent, reopen), func(t *testing.T) {
					f := &fakeAdapter{items: slices.Clone(test.items)}
					result := send(t, f, Policy{Silent: silent, Reopen: reopen})
					if result.Outcome != test.outcome || result.ID != test.id || result.Err != nil {
						t.Errorf("result = %+v", result)
					}
					if calls := strings.Join(f.calls, " "); calls != test.calls {
						t.Errorf("calls = %q, want %q", calls, test.calls)
					}
					if warnings := strings.Join(result.Warnings, "\n"); !strings.Contains(warnings, test.warning) || test.warning == "" && warnings != "" {
						t.Errorf("warnings = %q", warnings)
					}
				})
			}
		}
	}
}

func TestIdempotencyKeyFollowsClosedItems(t *testing.T) {
	item := engineItem()
	if got := item.IdempotencyKey(); got != item.Fingerprint+":0" {
		t.Errorf("key = %s", got)
	}
	// printf '1\n2' | shasum -a 256
	if got := item.IdempotencyKey("2", "1"); got != item.Fingerprint+":b598b3a62a3f" {
		t.Errorf("key = %s", got)
	}
	if item.IdempotencyKey("2", "1") != item.IdempotencyKey("1", "2") || item.IdempotencyKey("1") == item.IdempotencyKey("1", "2") {
		t.Error("the key must depend on the set of closed ids alone")
	}
	f := &fakeAdapter{items: []RemoteItem{remote("7", StateClosed, 1), remote("8", StateClosed, 2)}}
	send(t, f, Policy{})
	if f.keys[0] != item.IdempotencyKey("7", "8") || !strings.Contains(f.bodies[0], "previous item: https://tracker.example/8\n") {
		t.Errorf("key = %v, body:\n%s", f.keys, f.bodies[0])
	}
}

func TestExistingItemFromCreate(t *testing.T) {
	existing := func(id string, state State) RemoteItem {
		item := remote(id, state, 1)
		item.Existing = true
		return item
	}
	t.Run("open", func(t *testing.T) {
		f := &fakeAdapter{items: []RemoteItem{}, onMake: func(int) (RemoteItem, error) { return existing("5", StateOpen), nil }}
		if result := send(t, f, Policy{Silent: true}); result.Outcome != OutcomeUnchanged || result.ID != "5" {
			t.Errorf("result = %+v", result)
		}
	})
	// The tracker's find hides closed items.
	hidden := func() *fakeAdapter {
		f := &fakeAdapter{}
		f.onMake = func(n int) (RemoteItem, error) {
			if n == 1 {
				return existing("5", StateClosed), nil
			}
			f.items = []RemoteItem{remote("6", StateOpen, 2)}
			return f.items[0], nil
		}
		return f
	}
	t.Run("closed, new", func(t *testing.T) {
		f := hidden()
		result := send(t, f, Policy{})
		want := []string{engineItem().IdempotencyKey(), engineItem().IdempotencyKey("5")}
		if result.Outcome != OutcomeCreated || result.ID != "6" || !slices.Equal(f.keys, want) ||
			!slices.Contains(result.Warnings, "find omitted closed item 5") {
			t.Errorf("result = %+v, keys = %v", result, f.keys)
		}
	})
	t.Run("closed, reopen", func(t *testing.T) {
		f := hidden()
		f.onFind = func(int) ([]RemoteItem, error) { return nil, nil }
		f.items = []RemoteItem{remote("5", StateClosed, 1)}
		if result := send(t, f, Policy{Reopen: true}); result.Outcome != OutcomeReopened || result.ID != "5" || f.count(OperationCreate) != 1 {
			t.Errorf("result = %+v, calls = %v", result, f.calls)
		}
	})
	for name, items := range map[string][]RemoteItem{"twice": nil, "already known": {remote("5", StateClosed, 1)}} {
		t.Run(name, func(t *testing.T) {
			f := &fakeAdapter{items: items, onMake: func(int) (RemoteItem, error) { return existing("5", StateClosed), nil }}
			if result := send(t, f, Policy{}); result.Outcome != OutcomeError || result.Err.Kind != KindProtocol || result.ID != "5" {
				t.Errorf("result = %+v", result)
			}
		})
	}
}

func TestCreateConfirmation(t *testing.T) {
	lagged := CheckResult{FindStates: FindStatesAll, FindConsistency: ConsistencyLagged, HasStatus: true}
	made := func(int) (RemoteItem, error) { return remote("6", StateOpen, 1), nil }
	nothing := func(int) ([]RemoteItem, error) { return nil, nil }
	for name, test := range map[string]struct {
		adapter *fakeAdapter
		outcome Outcome
		kind    ErrorKind
		last    string
		warning string
	}{
		"immediate, missed": {&fakeAdapter{onMake: made, onFind: nothing}, OutcomeError, KindInvalid, "find", ""},
		"lagged, missed":    {&fakeAdapter{onMake: made, check: lagged}, OutcomeError, KindInvalid, "status", ""},
		"lagged, seen":      {&fakeAdapter{onMake: made, check: lagged, onFind: nothing, items: []RemoteItem{remote("6", StateOpen, 1)}}, OutcomeCreated, "", "status", ""},
		"find fails": {&fakeAdapter{onMake: made, onFind: func(n int) ([]RemoteItem, error) {
			if n == 1 {
				return nil, nil
			}
			return nil, Errorf(KindUnavailable, "down")
		}}, OutcomeCreated, "", "find", "not confirmed"},
		"a race made two": {&fakeAdapter{onMake: made, onFind: func(n int) ([]RemoteItem, error) {
			if n == 1 {
				return nil, nil
			}
			return []RemoteItem{remote("6", StateOpen, 1), remote("7", StateOpen, 1)}, nil
		}}, OutcomeCreated, "", "find", "several open items"},
	} {
		t.Run(name, func(t *testing.T) {
			result := send(t, test.adapter, Policy{})
			if result.Outcome != test.outcome || result.ID != "6" || result.URL != "https://tracker.example/6" ||
				result.Err != nil && result.Err.Kind != test.kind {
				t.Errorf("result = %+v", result)
			}
			if calls := test.adapter.calls; calls[len(calls)-1] != test.last {
				t.Errorf("calls = %v", calls)
			}
			if !strings.Contains(strings.Join(result.Warnings, "\n"), test.warning) {
				t.Errorf("warnings = %v", result.Warnings)
			}
		})
	}
}

func TestUnlabelledCreateNamesTheItem(t *testing.T) {
	f := &fakeAdapter{onMake: func(int) (RemoteItem, error) {
		item := remote("6", StateOpen, 1)
		return RemoteItem{}, &Error{Kind: KindInvalid, Message: "fingerprint label not applied", Item: &item}
	}}
	if result := send(t, f, Policy{}); result.Outcome != OutcomeError || result.URL != "https://tracker.example/6" {
		t.Errorf("result = %+v", result)
	}
}

func TestWritesAreNotRetried(t *testing.T) {
	down := Errorf(KindUnavailable, "down")
	f := &fakeAdapter{onMake: func(int) (RemoteItem, error) { return RemoteItem{}, down }}
	if result := send(t, f, Policy{}); result.Outcome != OutcomeError || f.count(OperationCreate) != 1 || f.count(OperationFind) != 2 {
		t.Errorf("result = %+v, calls = %v", result, f.calls)
	}
	f = &fakeAdapter{items: []RemoteItem{remote("5", StateOpen, 1)}, onWrite: down}
	if result := send(t, f, Policy{}); result.Outcome != OutcomeError || result.ID != "5" || f.count(OperationComment) != 1 {
		t.Errorf("result = %+v, calls = %v", result, f.calls)
	}
}

func TestReadsRetryOnce(t *testing.T) {
	for kind, calls := range map[ErrorKind]int{
		KindUnavailable: 2, KindRateLimited: 2, KindAuth: 1, KindProtocol: 1, KindInvalid: 1, KindNotFound: 1,
	} {
		f := &fakeAdapter{onFind: func(int) ([]RemoteItem, error) { return nil, Errorf(kind, "refused") }}
		if result := send(t, f, Policy{}); result.Err == nil || result.Err.Kind != kind || f.count(OperationFind) != calls || f.count(OperationCreate) != 0 {
			t.Errorf("%s: result = %+v, calls = %v", kind, result, f.calls)
		}
	}
}

func TestOperationTimeout(t *testing.T) {
	f := &fakeAdapter{onCheck: func(ctx context.Context, _ int) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	client := testClient(f)
	client.timeout = time.Millisecond
	_, err := client.Check(t.Context(), "acme-api")
	if failure, ok := errors.AsType[*Error](err); !ok || failure.Kind != KindUnavailable || f.count(OperationCheck) != 2 {
		t.Errorf("error = %v, calls = %v", err, f.calls)
	}
}

func TestCheckContract(t *testing.T) {
	for name, check := range map[string]CheckResult{
		"no states":             {FindConsistency: ConsistencyImmediate},
		"open only":             {FindStates: "open", FindConsistency: ConsistencyImmediate},
		"no consistency":        {FindStates: FindStatesAll},
		"lagged without status": {FindStates: FindStatesAll, FindConsistency: ConsistencyLagged},
	} {
		f := &fakeAdapter{check: check}
		if result := send(t, f, Policy{}); result.Err == nil || result.Err.Kind != KindProtocol || len(f.calls) != 1 {
			t.Errorf("%s: result = %+v, calls = %v", name, result, f.calls)
		}
	}
}

func TestOldestOpenItem(t *testing.T) {
	for name, test := range map[string]struct {
		items []RemoteItem
		want  string
	}{
		"by date":         {[]RemoteItem{remote("1", StateOpen, 5), remote("2", StateOpen, 3)}, "2"},
		"no date is last": {[]RemoteItem{remote("1", StateOpen, 0), remote("2", StateOpen, 3)}, "2"},
		"numeric ids":     {[]RemoteItem{remote("10", StateOpen, 3), remote("9", StateOpen, 3)}, "9"},
		"beyond 64 bits":  {[]RemoteItem{remote("100000000000000000000", StateOpen, 0), remote("99999999999999999999", StateOpen, 0)}, "99999999999999999999"},
		"ids by bytes":    {[]RemoteItem{remote("b-10", StateOpen, 0), remote("b-9", StateOpen, 0)}, "b-10"},
		"mixed ids":       {[]RemoteItem{remote("10", StateOpen, 3), remote("9x", StateOpen, 3)}, "10"},
	} {
		for range 2 {
			r := &report{}
			if got := r.oldest(test.items); got.ID != test.want {
				t.Errorf("%s: oldest = %s, want %s", name, got.ID, test.want)
			}
			slices.Reverse(test.items)
		}
	}
}

func TestAnswersAreUntrusted(t *testing.T) {
	foreign := RemoteItem{ID: "-x", State: "odd", Fingerprint: "v1-other"}
	for name, change := range map[string]func(*RemoteItem){
		"option id": func(i *RemoteItem) { i.ID = "--delete" },
		"no id":     func(i *RemoteItem) { i.ID = "" },
		"secret id": func(i *RemoteItem) { i.ID = testSecret },
		"two words": func(i *RemoteItem) { i.ID = "1 2" },
		"state":     func(i *RemoteItem) { i.State = "in progress" },
	} {
		item := remote("5", StateOpen, 1)
		change(&item)
		result := send(t, &fakeAdapter{items: []RemoteItem{foreign, item}}, Policy{})
		if result.Err == nil || result.Err.Kind != KindProtocol || strings.Contains(result.Err.Error(), testSecret) {
			t.Errorf("%s: result = %+v", name, result)
		}
	}
	for _, link := range []string{"javascript:alert(1)", "https://tracker.example/?token=abc", "https://tracker.example/" + testSecret} {
		item := remote("5", StateOpen, 1)
		item.URL = link
		result := send(t, &fakeAdapter{items: []RemoteItem{item}}, Policy{})
		if result.Outcome != OutcomeCommented || result.URL != "" || len(result.Warnings) != 1 {
			t.Errorf("%s: result = %+v", link, result)
		}
	}
}

func TestErrorTextIsRedacted(t *testing.T) {
	text := "refused " + testSecret
	f := &fakeAdapter{onFind: func(int) ([]RemoteItem, error) {
		return nil, &Error{Kind: KindInvalid, Message: "the tracker refused", Response: text, Stderr: text}
	}}
	result := send(t, f, Policy{})
	if result.Err.Response != "refused [redacted]" || result.Err.Stderr != "refused [redacted]" {
		t.Errorf("error = %+v", result.Err)
	}
	client := NewClient(f, NewRedactor(nil, Paths{}, true), 0)
	_, err := client.Find(t.Context(), engineItem(), "")
	if failure, _ := errors.AsType[*Error](err); failure.Response != Withheld || failure.Stderr != Withheld {
		t.Errorf("error = %+v", failure)
	}
}

func TestSendStopsWithTheRun(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := &fakeAdapter{onFind: func(int) ([]RemoteItem, error) {
		cancel()
		return nil, errors.New("interrupted")
	}}
	results, _ := Send(ctx, testClient(f), Policy{}, "acme-api", []Item{engineItem(), engineItem()})
	if len(results) != 2 || results[1].Outcome != OutcomeError || results[1].Err.Kind != KindUnavailable || f.count(OperationFind) != 1 {
		t.Errorf("results = %+v, calls = %v", results, f.calls)
	}
}

func TestStderrExcerpt(t *testing.T) {
	r := NewRedactor([]string{testSecret}, Paths{}, false)
	long := strings.Repeat("line\n", 2000) + "last"
	if e := r.StderrExcerpt(long, false); len(e.Text) > maxStderrBytes || !e.Truncated || !strings.HasSuffix(e.Text, "last") {
		t.Errorf("excerpt = %d bytes, truncated = %t", len(e.Text), e.Truncated)
	}
	// Only the second half of a secret is left at the start.
	if e := r.StderrExcerpt(testSecret[4:]+"\nlast", true); !e.Withheld {
		t.Errorf("excerpt = %+v", e)
	}
}

func TestCurrent(t *testing.T) {
	at := func(day int) time.Time { return time.Date(2026, 12, day, 0, 0, 0, 0, time.UTC) }
	item := func(id string, state State, day int) RemoteItem {
		return RemoteItem{ID: id, State: state, CreatedAt: at(day), UpdatedAt: at(day)}
	}

	got, warnings := Current([]RemoteItem{item("3", StateOpen, 3), item("1", StateClosed, 1), item("2", StateOpen, 2)})
	if got.ID != "2" || len(warnings) != 1 {
		t.Errorf("open: item = %+v, warnings = %v", got, warnings)
	}
	got, warnings = Current([]RemoteItem{item("1", StateClosed, 1), item("2", StateClosed, 2)})
	if got.ID != "2" || len(warnings) != 0 {
		t.Errorf("closed: item = %+v, warnings = %v", got, warnings)
	}
}

func TestNoWriteWarningWhenTheRunEndedBefore(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := &fakeAdapter{onFind: func(int) ([]RemoteItem, error) {
		cancel()
		return nil, nil
	}}
	results, _ := Send(ctx, testClient(f), Policy{}, "acme-api", []Item{engineItem()})
	if r := results[0]; r.Outcome != OutcomeError || len(r.Warnings) != 0 || f.count(OperationCreate) != 0 || f.count(OperationFind) != 1 {
		t.Errorf("result = %+v, calls = %v", r, f.calls)
	}
}
