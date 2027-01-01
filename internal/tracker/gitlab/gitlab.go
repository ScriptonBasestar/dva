// Package gitlab is the tracker adapter of GitLab issues, over the REST API v4.
//
// docs/76-issue-tracker-adapters.md owns the contract.
package gitlab

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/tracker"
	"github.com/ScriptonBasestar/dva/internal/tracker/rest"
)

// minAccessLevel is Planner. A version without that role has no level between Guest (10) and
// Reporter (20), so the same bound asks for Reporter there.
const minAccessLevel = 15

// Options configure the adapter.
type Options struct {
	BaseURL      string // the address of the instance, without /api/v4
	Project      string // a path or a numeric id
	TokenEnv     string
	CAFile       string
	InsecureHTTP bool
	LookupEnv    func(name string) (string, bool)
}

type adapter struct {
	client  *rest.Client
	project string // the API path of the project
}

// New returns the adapter. It contacts nothing, and a token variable that is not set or holds
// an unusable value is an auth error.
func New(options Options) (tracker.Adapter, error) {
	token, err := rest.Token(options.LookupEnv, "tracker.gitlab.token_env", options.TokenEnv)
	if err != nil {
		return nil, err
	}
	project, err := rest.Segment(options.Project)
	if err != nil {
		return nil, err
	}
	client, err := rest.New(rest.Options{
		BaseURL:      strings.TrimRight(options.BaseURL, "/") + "/api/v4",
		InsecureHTTP: options.InsecureHTTP, CAFile: options.CAFile,
		Header:  http.Header{"Private-Token": {token}, "User-Agent": {"dva"}},
		Secrets: []string{token},
	})
	if err != nil {
		return nil, err
	}
	return &adapter{client: client, project: "/projects/" + project}, nil
}

type issue struct {
	IID         int64     `json:"iid"`
	WebURL      string    `json:"web_url"`
	State       string    `json:"state"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Labels      []string  `json:"labels"`
}

func item(found issue) (tracker.RemoteItem, error) {
	if found.IID <= 0 {
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindProtocol, "an issue has no iid")
	}
	state := tracker.State(found.State)
	if found.State == "opened" {
		state = tracker.StateOpen
	}
	return tracker.RemoteItem{
		ID: strconv.FormatInt(found.IID, 10), URL: found.WebURL, State: state,
		Fingerprint: rest.Fingerprint(found.Description), CreatedAt: found.CreatedAt, UpdatedAt: found.UpdatedAt,
	}, nil
}

type access struct {
	Level int `json:"access_level"`
}

// Check needs access level 15: GitLab drops the labels of a new issue below it, and an item
// without its label is never found again.
func (a *adapter) Check(ctx context.Context, _ tracker.Request) (tracker.CheckResult, error) {
	var user struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		Admin    bool   `json:"is_admin"`
	}
	if _, err := a.client.Do(ctx, http.MethodGet, "/user", nil, &user); err != nil {
		return tracker.CheckResult{}, err
	}
	var project struct {
		Permissions struct {
			Project *access `json:"project_access"`
			Group   *access `json:"group_access"`
		} `json:"permissions"`
	}
	if _, err := a.client.Do(ctx, http.MethodGet, a.project, nil, &project); err != nil {
		return tracker.CheckResult{}, err
	}
	level := 0
	for _, granted := range []*access{project.Permissions.Project, project.Permissions.Group} {
		if granted != nil {
			level = max(level, granted.Level)
		}
	}
	if level < minAccessLevel && !user.Admin {
		// The project answer leaves out a membership through an invited group.
		var member access
		_, err := a.client.Do(ctx, http.MethodGet, a.project+"/members/all/"+strconv.FormatInt(user.ID, 10), nil, &member)
		if err != nil && !refusedMember(err) {
			return tracker.CheckResult{}, err
		}
		if max(level, member.Level) < minAccessLevel {
			return tracker.CheckResult{}, tracker.Errorf(tracker.KindAuth,
				"the account of the token needs access level %d (Planner) or higher on the project, so that GitLab keeps the labels of a new issue", minAccessLevel)
		}
	}
	return tracker.CheckResult{
		Principal: user.Username, FindStates: tracker.FindStatesAll,
		FindConsistency: tracker.ConsistencyImmediate, HasStatus: true,
	}, nil
}

// refusedMember says that the tracker answered that there is no such member to see, which
// leaves the level of the project answer.
func refusedMember(err error) bool {
	failure, ok := errors.AsType[*tracker.Error](err)
	return ok && (failure.Kind == tracker.KindNotFound || failure.Kind == tracker.KindAuth)
}

// Find lists the issues with the label. No state is sent, which means every state.
func (a *adapter) Find(ctx context.Context, request tracker.Request) ([]tracker.RemoteItem, error) {
	var items []tracker.RemoteItem
	first := a.project + "/issues?labels=" + url.QueryEscape(request.Label)
	err := rest.Pages(first, func(target string) (string, error) {
		var page []issue
		response, err := a.client.Do(ctx, http.MethodGet, target, nil, &page)
		if err != nil {
			return "", err
		}
		if page == nil {
			return "", tracker.Errorf(tracker.KindProtocol, "the answer is not a list of issues")
		}
		for _, found := range page {
			answer, err := item(found)
			if err != nil {
				return "", err
			}
			items = append(items, answer)
		}
		return a.next(first, response)
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

// next prefers the page number to the Link header, whose address a TLS proxy in front of the
// instance can get wrong. Keyset pagination sends only Link.
func (a *adapter) next(first string, response rest.Response) (string, error) {
	values, ok := response.Header["X-Next-Page"]
	if !ok {
		return a.client.NextLink(response)
	}
	if len(values) == 0 || values[0] == "" {
		return "", nil
	}
	page, err := rest.Number(values[0])
	if err != nil {
		return "", tracker.Errorf(tracker.KindProtocol, "the next page number is not a number")
	}
	return first + "&page=" + page, nil
}

func (a *adapter) Create(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	var created issue
	body := map[string]string{
		"title": text(request.Title), "description": noQuickActions(text(request.Body)),
		"labels": strings.Join(request.Labels, ","),
	}
	if _, err := a.client.Do(ctx, http.MethodPost, a.project+"/issues", body, &created); err != nil {
		return tracker.RemoteItem{}, err
	}
	answer, err := item(created)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	if !slices.ContainsFunc(created.Labels, func(l string) bool { return strings.EqualFold(l, request.Label) }) {
		return tracker.RemoteItem{}, &tracker.Error{
			Kind: tracker.KindInvalid, Item: &answer,
			Message: "fingerprint label not applied: GitLab drops the labels of an account below Planner",
		}
	}
	return answer, nil
}

// noQuickActions indents every line that starts with /. GitLab runs such a line as a command,
// and an excerpt holds text that a failing program wrote.
func noQuickActions(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "/") {
			lines[i] = " " + line
		}
	}
	return strings.Join(lines, "\n")
}

// Comment reads the issue first: the answer to a note does not hold it, and an issue that lost
// its fingerprint since find gets no note.
func (a *adapter) Comment(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	path, err := a.issuePath(request)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	current, err := a.Status(ctx, request)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	if current.Fingerprint != request.Fingerprint {
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindInvalid, "the issue no longer holds the fingerprint")
	}
	body := map[string]string{"body": noQuickActions(text(request.Body))}
	if _, err := a.client.Do(ctx, http.MethodPost, path+"/notes", body, nil); err != nil {
		return tracker.RemoteItem{}, err
	}
	return current, nil
}

func (a *adapter) Reopen(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	return a.one(ctx, http.MethodPut, request, map[string]string{"state_event": "reopen"})
}

func (a *adapter) Status(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	return a.one(ctx, http.MethodGet, request, nil)
}

// one sends a request about an existing issue whose answer is that issue.
func (a *adapter) one(ctx context.Context, method string, request tracker.Request, body any) (tracker.RemoteItem, error) {
	path, err := a.issuePath(request)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	var found issue
	if _, err := a.client.Do(ctx, method, path, body, &found); err != nil {
		return tracker.RemoteItem{}, err
	}
	return item(found)
}

func (a *adapter) issuePath(request tracker.Request) (string, error) {
	id, err := rest.Number(text(request.ID))
	if err != nil {
		return "", err
	}
	return a.project + "/issues/" + id, nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
