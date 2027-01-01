// Package github is the tracker adapter of GitHub issues, over the REST API.
//
// docs/76-issue-tracker-adapters.md owns the contract.
package github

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

const (
	defaultBaseURL = "https://api.github.com"
	apiVersion     = "2022-11-28"
)

// Options configure the adapter.
type Options struct {
	BaseURL      string // empty means https://api.github.com
	Repository   string // owner/name
	TokenEnv     string
	CAFile       string
	InsecureHTTP bool
	LookupEnv    func(name string) (string, bool)
}

type adapter struct {
	client     *rest.Client
	repository string // the API path of the repository
}

// New returns the adapter. It contacts nothing, and a token variable that is not set or holds
// an unusable value is an auth error.
func New(options Options) (tracker.Adapter, error) {
	token, err := rest.Token(options.LookupEnv, "tracker.github.token_env", options.TokenEnv)
	if err != nil {
		return nil, err
	}
	owner, name, _ := strings.Cut(options.Repository, "/")
	if owner, err = rest.Segment(owner); err != nil {
		return nil, err
	}
	if name, err = rest.Segment(name); err != nil {
		return nil, err
	}
	base := options.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	client, err := rest.New(rest.Options{
		BaseURL: base, InsecureHTTP: options.InsecureHTTP, CAFile: options.CAFile,
		Header: http.Header{
			"Authorization":        {"Bearer " + token},
			"Accept":               {"application/vnd.github+json"},
			"User-Agent":           {"dva"},
			"X-Github-Api-Version": {apiVersion},
		},
		Secrets: []string{token},
	})
	if err != nil {
		return nil, err
	}
	return &adapter{client: client, repository: "/repos/" + owner + "/" + name}, nil
}

type issue struct {
	Number    int64     `json:"number"`
	HTMLURL   string    `json:"html_url"`
	State     string    `json:"state"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Labels    []label   `json:"labels"`
	// PullRequest is set on a pull request, which the issue list returns too.
	PullRequest *struct{} `json:"pull_request"`
}

type label struct {
	Name string `json:"name"`
}

func item(found issue) (tracker.RemoteItem, error) {
	if found.Number <= 0 {
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindProtocol, "an issue has no number")
	}
	return tracker.RemoteItem{
		ID: strconv.FormatInt(found.Number, 10), URL: found.HTMLURL, State: tracker.State(found.State),
		Fingerprint: rest.Fingerprint(found.Body), CreatedAt: found.CreatedAt, UpdatedAt: found.UpdatedAt,
	}, nil
}

// Check needs push permission: GitHub drops the labels of a new issue without it, and an item
// without its label is never found again.
func (a *adapter) Check(ctx context.Context, _ tracker.Request) (tracker.CheckResult, error) {
	result := tracker.CheckResult{
		FindStates: tracker.FindStatesAll, FindConsistency: tracker.ConsistencyImmediate, HasStatus: true,
	}
	var user struct {
		Login string `json:"login"`
	}
	// The token of a GitHub App, such as GITHUB_TOKEN of Actions, may not read /user.
	response, err := a.client.Do(ctx, http.MethodGet, "/user", nil, &user)
	if err != nil && !mayNotReadUser(response, err) {
		return tracker.CheckResult{}, err
	}
	result.Principal = user.Login
	var repository struct {
		Permissions *struct {
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	if _, err := a.client.Do(ctx, http.MethodGet, a.repository, nil, &repository); err != nil {
		return tracker.CheckResult{}, err
	}
	switch {
	case repository.Permissions == nil:
		result.Warnings = []string{"GitHub did not report the permissions of the token: without push permission a new issue loses its fingerprint label"}
	case !repository.Permissions.Push:
		return tracker.CheckResult{}, tracker.Errorf(tracker.KindAuth,
			"the token has no push permission on the repository (permissions.push), so GitHub would drop the labels of a new issue")
	}
	return result, nil
}

// mayNotReadUser says that err refuses /user for what the token is, not for its value or for
// too many requests.
func mayNotReadUser(response rest.Response, err error) bool {
	failure, ok := errors.AsType[*tracker.Error](err)
	return ok && (response.Status == http.StatusNotFound ||
		response.Status == http.StatusForbidden && failure.Kind == tracker.KindAuth)
}

// Find lists the issues with the label in every state (state=all). The list, unlike the search
// API, shows a new issue at once.
func (a *adapter) Find(ctx context.Context, request tracker.Request) ([]tracker.RemoteItem, error) {
	var items []tracker.RemoteItem
	first := a.repository + "/issues?state=all&labels=" + url.QueryEscape(request.Label)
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
			if found.PullRequest != nil {
				continue
			}
			answer, err := item(found)
			if err != nil {
				return "", err
			}
			items = append(items, answer)
		}
		return a.client.NextLink(response)
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (a *adapter) Create(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	var created issue
	body := map[string]any{"title": text(request.Title), "body": text(request.Body), "labels": request.Labels}
	if _, err := a.client.Do(ctx, http.MethodPost, a.repository+"/issues", body, &created); err != nil {
		return tracker.RemoteItem{}, err
	}
	answer, err := item(created)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	if !slices.ContainsFunc(created.Labels, func(l label) bool { return strings.EqualFold(l.Name, request.Label) }) {
		return tracker.RemoteItem{}, &tracker.Error{
			Kind: tracker.KindInvalid, Item: &answer,
			Message: "fingerprint label not applied: GitHub drops the labels of a token without push permission",
		}
	}
	return answer, nil
}

// Comment reads the issue first: the answer to a comment does not hold it, and an issue that
// lost its fingerprint since find gets no comment.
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
	body := map[string]string{"body": text(request.Body)}
	if _, err := a.client.Do(ctx, http.MethodPost, path+"/comments", body, nil); err != nil {
		return tracker.RemoteItem{}, err
	}
	return current, nil
}

func (a *adapter) Reopen(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	return a.one(ctx, http.MethodPatch, request, map[string]string{"state": "open"})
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
	return a.repository + "/issues/" + id, nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
