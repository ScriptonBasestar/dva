package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

// stubCommand returns an adapter whose every process ends with result, and the last process.
func stubCommand(t *testing.T, result ProcessResult) (Adapter, *Process) {
	t.Helper()
	last := &Process{}
	argv := map[Operation][]string{}
	for _, operation := range []Operation{OperationCheck, OperationFind, OperationCreate, OperationComment, OperationReopen, OperationStatus} {
		argv[operation] = []string{"tm", string(operation), "{label}", "{id}"}
	}
	adapter, err := NewCommand(CommandOptions{
		Argv:      argv,
		LookupEnv: func(string) (string, bool) { return "", false },
		Run: func(_ context.Context, process Process) (ProcessResult, error) {
			*last = process
			return result, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return adapter, last
}

func TestCommandFindResponses(t *testing.T) {
	own := `"fingerprint":"` + engineItem().Fingerprint + `"`
	const head = `{"protocol":"dva.tracker/v1",`
	for name, test := range map[string]struct {
		exit   int
		stdout string
		kind   ErrorKind // empty for success
		items  int       // of the requested fingerprint
	}{
		"none":                {0, head + `"items":[]}`, "", 0},
		"one":                 {0, head + `"items":[{"id":"5","state":"open",` + own + `}]}`, "", 1},
		"foreign is not read": {0, head + `"items":[{"id":7,"created_at":"odd","fingerprint":"v1-other"}]}`, "", 0},
		"no fingerprint":      {0, head + `"items":[{"id":"7","state":"open"}]}`, KindProtocol, 0},
		"null fingerprint":    {0, head + `"items":[{"id":"7","state":"open","fingerprint":null}]}`, KindProtocol, 0},
		"null items":          {0, head + `"items":null}`, KindProtocol, 0},
		"missing items":       {0, head + `"check":null}`, KindProtocol, 0},
		"numeric id":          {0, head + `"items":[{"id":5,"state":"open",` + own + `}]}`, KindProtocol, 0},
		"bad date":            {0, head + `"items":[{"id":"5","state":"open","created_at":"yesterday",` + own + `}]}`, KindProtocol, 0},
		"error with exit 0":   {0, head + `"items":[],"error":{"kind":"auth","message":"no"}}`, KindProtocol, 0},
		"documented error":    {1, head + `"error":{"kind":"rate_limited","message":"no"}}`, KindRateLimited, 0},
		"unknown kind":        {1, head + `"error":{"kind":"teapot","message":"no"}}`, KindProtocol, 0},
		"failed without JSON": {3, "oops", KindUnavailable, 0},
		"failed with items":   {3, head + `"items":[]}`, KindUnavailable, 0},
		"ended by a signal":   {-1, "", KindUnavailable, 0},
	} {
		t.Run(name, func(t *testing.T) {
			adapter, _ := stubCommand(t, ProcessResult{ExitCode: test.exit, Stdout: []byte(test.stdout)})
			items, err := adapter.Find(t.Context(), engineItem().Request(OperationFind, ""))
			if test.kind != "" {
				if failure, ok := errors.AsType[*Error](err); !ok || failure.Kind != test.kind {
					t.Errorf("error = %v, want %s", err, test.kind)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			items = slices.DeleteFunc(items, func(i RemoteItem) bool { return i.Fingerprint != engineItem().Fingerprint })
			if len(items) != test.items {
				t.Errorf("items = %+v", items)
			}
		})
	}
}

func TestCommandWritesNeedOneItem(t *testing.T) {
	adapter, _ := stubCommand(t, ProcessResult{Stdout: []byte(`{"protocol":"dva.tracker/v1","items":[]}`)})
	_, err := adapter.Create(t.Context(), engineItem().Request(OperationCreate, ""))
	if failure, ok := errors.AsType[*Error](err); !ok || failure.Kind != KindProtocol {
		t.Errorf("error = %v", err)
	}
}

func TestCommandPassesTextOnlyOnStdin(t *testing.T) {
	adapter, process := stubCommand(t, ProcessResult{Stdout: []byte(`{"protocol":"dva.tracker/v1","items":[]}`)})
	item := engineItem()
	for _, request := range []Request{item.Request(OperationCreate, ""), item.Request(OperationComment, "5")} {
		// The stub's empty answer is an error here; only what it received matters.
		if request.Operation == OperationCreate {
			_, _ = adapter.Create(t.Context(), request)
		} else {
			_, _ = adapter.Comment(t.Context(), request)
		}
		id := ""
		if request.ID != nil {
			id = *request.ID
		}
		if want := []string{"tm", string(request.Operation), item.Label, id}; !slices.Equal(process.Argv, want) {
			t.Errorf("argv = %q, want %q", process.Argv, want)
		}
		var sent Request
		if err := json.Unmarshal(process.Stdin, &sent); err != nil {
			t.Fatal(err)
		}
		if sent.Body == nil || *sent.Body != *request.Body {
			t.Errorf("%s: stdin = %s", request.Operation, process.Stdin)
		}
	}
}

func TestExpandArgvRunsOnce(t *testing.T) {
	id := "{project_key}"
	got := expandArgv([]string{"{id}", "--id={id}", "{project_key}"}, Request{ID: &id, ProjectKey: "{label}", Label: "dva-fp-x"})
	if want := []string{"{id}", "--id={project_key}", "{label}"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", strings.Join(got, " "), want)
	}
}

func TestCommandCreateNamesAnItemWithAnotherFingerprint(t *testing.T) {
	for name, field := range map[string]string{"other": `,"fingerprint":"v1-other"`, "missing": ""} {
		for id, want := range map[string]string{"7": "7", "--delete": "", testSecret: ""} {
			answer := `{"protocol":"dva.tracker/v1","items":[{"id":"` + id + `","url":"https://tracker.example/7","state":"open"` + field + `}]}`
			adapter, _ := stubCommand(t, ProcessResult{Stdout: []byte(answer)})
			client := NewClient(adapter, NewRedactor([]string{testSecret}, Paths{}, false), 0)
			_, err := client.create(t.Context(), engineItem().Request(OperationCreate, ""))
			failure, ok := errors.AsType[*Error](err)
			if !ok || failure.Kind != KindProtocol {
				t.Fatalf("%s: error = %v", name, err)
			}
			if want == "" {
				if failure.Item != nil {
					t.Errorf("%s: an unusable id was reported", name)
				}
				continue
			}
			if failure.Item == nil || failure.Item.ID != want || failure.Item.URL != "https://tracker.example/7" {
				t.Errorf("%s: item = %+v", name, failure.Item)
			}
		}
	}
}
