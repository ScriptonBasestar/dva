package tracker

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	maxResponseBytes = 1 << 20
	// stderrTailBytes is more than what is shown, so that redaction sees whole secrets.
	stderrTailBytes = 64 << 10
)

// Process is one run of a tracker command.
type Process struct {
	Argv       []string
	Env        []string // the whole environment of the child
	Stdin      []byte
	MaxStdout  int
	StderrTail int
}

// ProcessResult is the outcome of a Process that started. ExitCode is -1 after a signal.
type ProcessResult struct {
	ExitCode  int
	Stdout    []byte
	StdoutCut bool
	Stderr    []byte
	StderrCut bool
}

// RunProcess runs a process without a shell and ends its whole process group when ctx ends or
// stdout exceeds its limit. It returns an error only when ctx ended the process or it did not
// start.
type RunProcess func(ctx context.Context, process Process) (ProcessResult, error)

// CommandOptions configure the command adapter.
type CommandOptions struct {
	Argv map[Operation][]string
	// Env and SecretEnv name the variables the child gets besides PATH, HOME and LANG.
	Env       []string
	SecretEnv []string
	LookupEnv func(name string) (string, bool)
	Run       RunProcess
}

type commandAdapter struct {
	argv map[Operation][]string
	env  []string
	run  RunProcess
}

// NewCommand returns the adapter for a CLI that speaks the dva.tracker/v1 protocol. A variable
// of SecretEnv that is not set is an auth error.
func NewCommand(options CommandOptions) (Adapter, error) {
	env := map[string]string{}
	for _, name := range slices.Concat([]string{"PATH", "HOME", "LANG"}, options.Env) {
		if value, ok := options.LookupEnv(name); ok {
			env[name] = value
		}
	}
	for _, name := range options.SecretEnv {
		value, _ := options.LookupEnv(name)
		if strings.TrimSpace(value) == "" {
			return nil, Errorf(KindAuth, "the environment variable %s (tracker.command.secret_env) is not set", name)
		}
		env[name] = value
	}
	adapter := &commandAdapter{argv: options.Argv, run: options.Run}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		adapter.env = append(adapter.env, name+"="+env[name])
	}
	return adapter, nil
}

type commandResponse struct {
	Protocol string             `json:"protocol"`
	Items    *[]json.RawMessage `json:"items"`
	Check    *struct {
		Principal       string `json:"principal"`
		FindStates      string `json:"find_states"`
		FindConsistency string `json:"find_consistency"`
	} `json:"check"`
	Error *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
}

type commandItem struct {
	ID        string  `json:"id"`
	URL       string  `json:"url"`
	State     string  `json:"state"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
	Existing  bool    `json:"existing"`
}

func (a *commandAdapter) Check(ctx context.Context, request Request) (CheckResult, error) {
	response, err := a.call(ctx, request)
	if err != nil {
		return CheckResult{}, err
	}
	if response.Check == nil {
		return CheckResult{}, Errorf(KindProtocol, "the response has no check object")
	}
	return CheckResult{
		Principal: response.Check.Principal, FindStates: response.Check.FindStates,
		FindConsistency: Consistency(response.Check.FindConsistency),
		HasStatus:       len(a.argv[OperationStatus]) > 0,
	}, nil
}

func (a *commandAdapter) Find(ctx context.Context, request Request) ([]RemoteItem, error) {
	return a.items(ctx, request)
}

func (a *commandAdapter) Create(ctx context.Context, request Request) (RemoteItem, error) {
	return a.item(ctx, request)
}

func (a *commandAdapter) Comment(ctx context.Context, request Request) (RemoteItem, error) {
	return a.item(ctx, request)
}

func (a *commandAdapter) Reopen(ctx context.Context, request Request) (RemoteItem, error) {
	return a.item(ctx, request)
}

func (a *commandAdapter) Status(ctx context.Context, request Request) (RemoteItem, error) {
	return a.item(ctx, request)
}

func (a *commandAdapter) item(ctx context.Context, request Request) (RemoteItem, error) {
	items, err := a.items(ctx, request)
	if err != nil {
		return RemoteItem{}, err
	}
	if len(items) != 1 {
		return RemoteItem{}, Errorf(KindProtocol, "%s must return exactly one item", request.Operation)
	}
	return items[0], nil
}

func (a *commandAdapter) items(ctx context.Context, request Request) ([]RemoteItem, error) {
	response, err := a.call(ctx, request)
	if err != nil {
		return nil, err
	}
	if response.Items == nil {
		// Read as "no items", this would create a duplicate on every run.
		return nil, Errorf(KindProtocol, "the response has no items list")
	}
	items := make([]RemoteItem, 0, len(*response.Items))
	for _, raw := range *response.Items {
		item, err := decodeItem(raw, request)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// decodeItem reads an item of another fingerprint only as far as needed to drop it, or to name it
// when create returned it. An item without a fingerprint is refused: dropped, it would look like
// "no items" and be created again.
func decodeItem(raw json.RawMessage, request Request) (RemoteItem, error) {
	malformed := Errorf(KindProtocol, "an item does not have the documented shape")
	var owner struct {
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.Unmarshal(raw, &owner); err != nil {
		return RemoteItem{}, malformed
	}
	if owner.Fingerprint != request.Fingerprint {
		foreign := RemoteItem{Fingerprint: owner.Fingerprint}
		if request.Operation == OperationCreate {
			var where struct {
				ID  string `json:"id"`
				URL string `json:"url"`
			}
			// A field of another type stays empty, and the client drops an unusable id.
			_ = json.Unmarshal(raw, &where)
			foreign.ID, foreign.URL = where.ID, where.URL
		}
		if owner.Fingerprint != "" {
			return foreign, nil
		}
		failure := Errorf(KindProtocol, "an item has no fingerprint")
		if request.Operation == OperationCreate {
			failure.Item = &foreign
		}
		return RemoteItem{}, failure
	}
	var fields commandItem
	if err := json.Unmarshal(raw, &fields); err != nil {
		return RemoteItem{}, malformed
	}
	item := RemoteItem{
		ID: fields.ID, URL: fields.URL, State: State(fields.State),
		Fingerprint: owner.Fingerprint, Existing: fields.Existing,
	}
	for _, date := range []struct {
		text *string
		into *time.Time
	}{{fields.CreatedAt, &item.CreatedAt}, {fields.UpdatedAt, &item.UpdatedAt}} {
		if date.text == nil {
			continue
		}
		parsed, err := time.Parse(time.RFC3339, *date.text)
		if err != nil {
			return RemoteItem{}, Errorf(KindProtocol, "an item has a date that is not RFC 3339")
		}
		*date.into = parsed
	}
	return item, nil
}

func (a *commandAdapter) call(ctx context.Context, request Request) (commandResponse, error) {
	template := a.argv[request.Operation]
	if len(template) == 0 {
		return commandResponse{}, Errorf(KindInvalid, "tracker.command.%s is not configured", request.Operation)
	}
	stdin, err := json.Marshal(request)
	if err != nil {
		return commandResponse{}, Errorf(KindInvalid, "the request could not be encoded")
	}
	result, err := a.run(ctx, Process{
		Argv: expandArgv(template, request), Env: a.env, Stdin: stdin,
		MaxStdout: maxResponseBytes, StderrTail: stderrTailBytes,
	})
	if err != nil && ctx.Err() == nil {
		return commandResponse{}, &Error{Kind: KindUnavailable, Message: "the command could not be run", Response: err.Error()}
	}
	if err != nil {
		return commandResponse{}, err
	}
	response, failure := readResponse(result)
	if failure != nil {
		failure.Stderr, failure.StderrCut = string(result.Stderr), result.StderrCut
		return commandResponse{}, failure
	}
	return response, nil
}

// expandArgv fills the placeholders in one pass, so a value that looks like a placeholder stays
// as it is. The program name is never expanded.
func expandArgv(template []string, request Request) []string {
	id := ""
	if request.ID != nil {
		id = *request.ID
	}
	values := strings.NewReplacer("{fingerprint}", request.Fingerprint, "{label}", request.Label,
		"{id}", id, "{project_key}", request.ProjectKey)
	argv := slices.Clone(template)
	for i := range argv[1:] {
		argv[i+1] = values.Replace(argv[i+1])
	}
	return argv
}

// readResponse maps an exit status and stdout to a response or a typed error.
func readResponse(result ProcessResult) (commandResponse, *Error) {
	if result.StdoutCut {
		return commandResponse{}, Errorf(KindProtocol, "the command wrote more than 1 MiB to stdout")
	}
	var response commandResponse
	// Unmarshal refuses anything after the object. Its error quotes stdout, so it is not shown.
	err := json.Unmarshal(result.Stdout, &response)
	failed := result.ExitCode != 0
	switch {
	case failed && (err != nil || response.Error == nil):
		if result.ExitCode < 0 {
			return commandResponse{}, Errorf(KindUnavailable, "a signal ended the command")
		}
		return commandResponse{}, Errorf(KindUnavailable, "the command exited with status %d", result.ExitCode)
	case err != nil:
		return commandResponse{}, Errorf(KindProtocol, "stdout is not one %s JSON object", Protocol)
	case response.Protocol != Protocol:
		return commandResponse{}, Errorf(KindProtocol, "the response does not declare protocol %s", Protocol)
	case failed:
		kind := ErrorKind(response.Error.Kind)
		if !kind.known() {
			return commandResponse{}, &Error{Kind: KindProtocol, Message: "the command failed with an unknown error kind", Response: response.Error.Message}
		}
		return commandResponse{}, &Error{Kind: kind, Message: "the command failed", Response: response.Error.Message}
	case response.Error != nil:
		return commandResponse{}, &Error{Kind: KindProtocol, Message: "the command returned an error with exit status 0", Response: response.Error.Message}
	}
	return response, nil
}
