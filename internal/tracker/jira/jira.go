// Package jira is the tracker adapter of Jira Cloud (REST v3) and Jira Data Center (REST v2).
//
// docs/76-issue-tracker-adapters.md owns the contract.
package jira

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/tracker"
	"github.com/ScriptonBasestar/dva/internal/tracker/rest"
)

// pageSize is what one search request asks for. Jira may answer with fewer.
const pageSize = 50

// Options configure the adapter.
type Options struct {
	BaseURL string // the site, without /rest
	// Cloud selects REST v3, ADF bodies and basic authentication. Otherwise the adapter speaks
	// to Data Center: REST v2, wiki markup and a personal access token.
	Cloud     bool
	Project   string // the project key
	IssueType string
	TokenEnv  string
	EmailEnv  string // Cloud only
	// ReopenTransition is the name of the workflow transition Reopen runs.
	ReopenTransition string
	// Comments and Reopens say what the policy will do, so that Check asks for those rights.
	Comments     bool
	Reopens      bool
	CAFile       string
	InsecureHTTP bool
	LookupEnv    func(name string) (string, bool)
}

type adapter struct {
	client  *rest.Client
	options Options
	api     string // "/rest/api/2" or "/rest/api/3"
	site    string
}

// New returns the adapter. It contacts nothing, and a variable that is not set or holds an
// unusable value is an auth error.
func New(options Options) (tracker.Adapter, error) {
	token, err := rest.Token(options.LookupEnv, "tracker.jira.token_env", options.TokenEnv)
	if err != nil {
		return nil, err
	}
	api, authorization, secrets := "/rest/api/2", "Bearer "+token, []string{token}
	if options.Cloud {
		email, err := rest.Account(options.LookupEnv, "tracker.jira.email_env", options.EmailEnv)
		if err != nil {
			return nil, err
		}
		pair := base64.StdEncoding.EncodeToString([]byte(email + ":" + token))
		api, authorization, secrets = "/rest/api/3", "Basic "+pair, []string{token, pair}
	}
	client, err := rest.New(rest.Options{
		BaseURL: options.BaseURL, InsecureHTTP: options.InsecureHTTP, CAFile: options.CAFile,
		Header: http.Header{
			"Authorization": {authorization},
			"Accept":        {"application/json"},
			"User-Agent":    {"dva"},
		},
		Secrets: secrets,
	})
	if err != nil {
		return nil, err
	}
	return &adapter{client: client, options: options, api: api, site: strings.TrimRight(options.BaseURL, "/")}, nil
}

// Check asks who the account is, then for the rights the policy needs in the project.
func (a *adapter) Check(ctx context.Context, _ tracker.Request) (tracker.CheckResult, error) {
	var myself struct {
		Name        string `json:"name"`
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
	}
	// First, so that a refused credential does not read as a missing permission.
	if _, err := a.client.Do(ctx, http.MethodGet, a.api+"/myself", nil, &myself); err != nil {
		return tracker.CheckResult{}, err
	}
	required := []string{"BROWSE_PROJECTS", "CREATE_ISSUES"}
	if a.options.Comments || a.options.Reopens {
		required = append(required, "ADD_COMMENTS")
	}
	if a.options.Reopens {
		required = append(required, "TRANSITION_ISSUES")
	}
	query := url.Values{"projectKey": {a.options.Project}}
	// Cloud refuses the request without the list. Data Center reports every permission.
	if a.options.Cloud {
		query.Set("permissions", strings.Join(required, ","))
	}
	var answer struct {
		Permissions map[string]struct {
			Have bool `json:"havePermission"`
		} `json:"permissions"`
	}
	if _, err := a.client.Do(ctx, http.MethodGet, a.api+"/mypermissions?"+query.Encode(), nil, &answer); err != nil {
		return tracker.CheckResult{}, err
	}
	if answer.Permissions == nil {
		return tracker.CheckResult{}, tracker.Errorf(tracker.KindProtocol, "the answer holds no permissions")
	}
	missing := slices.DeleteFunc(required, func(name string) bool { return answer.Permissions[name].Have })
	if len(missing) > 0 {
		return tracker.CheckResult{}, tracker.Errorf(tracker.KindAuth,
			"the account lacks %s in project %s", strings.Join(missing, ", "), a.options.Project)
	}
	result := tracker.CheckResult{
		Principal:  myself.DisplayName,
		FindStates: tracker.FindStatesAll, FindConsistency: tracker.ConsistencyLagged, HasStatus: true,
	}
	if result.Principal == "" {
		result.Principal = myself.Name + myself.AccountID
	}
	// Cloud search shows a new issue when it is named in reconcileIssues.
	if a.options.Cloud {
		result.FindConsistency = tracker.ConsistencyImmediate
	}
	return result, nil
}

type issue struct {
	ID     string  `json:"id"`
	Key    string  `json:"key"`
	Fields *fields `json:"fields"`
}

type fields struct {
	// Description is an ADF document on Cloud and a string on Data Center.
	Description json.RawMessage `json:"description"`
	Labels      []string        `json:"labels"`
	Created     string          `json:"created"`
	Updated     string          `json:"updated"`
	Status      *struct {
		Category struct {
			Key string `json:"key"`
		} `json:"statusCategory"`
	} `json:"status"`
}

var readFields = []string{"description", "labels", "status", "created", "updated"}

var keyFormat = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,99}-[1-9][0-9]{0,18}$`)

// reference checks the id and key of an issue and returns its page.
func (a *adapter) reference(id, key string) (string, error) {
	if _, err := rest.Number(id); err != nil || !keyFormat.MatchString(key) {
		return "", tracker.Errorf(tracker.KindProtocol, "an issue has no usable id and key")
	}
	return a.site + "/browse/" + key, nil
}

func (a *adapter) item(found issue) (tracker.RemoteItem, error) {
	address, err := a.reference(found.ID, found.Key)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	if found.Fields == nil || found.Fields.Status == nil || found.Fields.Status.Category.Key == "" {
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindProtocol, "an issue has no status category")
	}
	body, err := a.plain(found.Fields.Description)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	state := tracker.StateOpen
	if found.Fields.Status.Category.Key == "done" {
		state = tracker.StateClosed
	}
	return tracker.RemoteItem{
		ID: found.ID, URL: address, State: state, Fingerprint: rest.Fingerprint(body),
		CreatedAt: timestamp(found.Fields.Created), UpdatedAt: timestamp(found.Fields.Updated),
	}, nil
}

// timestamp reads the time format of Jira, whose offset has no colon. The zero time means
// unknown.
func timestamp(value string) time.Time {
	for _, layout := range []string{"2006-01-02T15:04:05.999999999-0700", time.RFC3339Nano} {
		if t, err := time.Parse(layout, value); err == nil {
			return t
		}
	}
	return time.Time{}
}

// Find searches the project for the label, in every state.
func (a *adapter) Find(ctx context.Context, request tracker.Request) ([]tracker.RemoteItem, error) {
	jql := "project = " + quote(a.options.Project) + " AND labels = " + quote(request.Label)
	search := a.searchDataCenter
	if a.options.Cloud {
		search = a.searchCloud
	}
	found, err := search(ctx, jql, request.CreatedID)
	if err != nil {
		return nil, err
	}
	var items []tracker.RemoteItem
	for _, one := range found {
		item, err := a.item(one)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// quote makes a JQL string literal.
func quote(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// searchCloud pages with nextPageToken. createdID names an issue the search must already show.
func (a *adapter) searchCloud(ctx context.Context, jql, createdID string) ([]issue, error) {
	body := map[string]any{"jql": jql, "fields": readFields, "maxResults": pageSize}
	if createdID != "" {
		id, err := strconv.ParseInt(createdID, 10, 64)
		if err != nil {
			return nil, tracker.Errorf(tracker.KindInvalid, "the item id is not a positive number")
		}
		body["reconcileIssues"] = []int64{id}
	}
	var found []issue
	seen := map[string]bool{}
	err := rest.Pages("", func(token string) (string, error) {
		if token != "" {
			body["nextPageToken"] = token
		}
		var page struct {
			Issues []issue `json:"issues"`
			Next   string  `json:"nextPageToken"`
		}
		if _, err := a.client.Do(ctx, http.MethodPost, a.api+"/search/jql", body, &page); err != nil {
			return "", err
		}
		if page.Issues == nil {
			return "", tracker.Errorf(tracker.KindProtocol, "the answer is not a list of issues")
		}
		found = append(found, page.Issues...)
		if seen[page.Next] {
			return "", tracker.Errorf(tracker.KindProtocol, "the search repeats a page token")
		}
		seen[page.Next] = page.Next != ""
		return page.Next, nil
	})
	return found, err
}

// searchDataCenter pages with startAt. A fixed order keeps the pages from overlapping.
func (a *adapter) searchDataCenter(ctx context.Context, jql, _ string) ([]issue, error) {
	query := url.Values{
		"jql": {jql + " ORDER BY key"}, "fields": {strings.Join(readFields, ",")}, "maxResults": {strconv.Itoa(pageSize)},
	}
	var found []issue
	err := rest.Pages("0", func(start string) (string, error) {
		query.Set("startAt", start)
		var page struct {
			Issues []issue `json:"issues"`
			Total  *int    `json:"total"`
		}
		if _, err := a.client.Do(ctx, http.MethodGet, a.api+"/search?"+query.Encode(), nil, &page); err != nil {
			return "", err
		}
		if page.Issues == nil || page.Total == nil {
			return "", tracker.Errorf(tracker.KindProtocol, "the answer is not a list of issues")
		}
		found = append(found, page.Issues...)
		switch {
		case len(found) >= *page.Total:
			return "", nil
		case len(page.Issues) == 0:
			return "", tracker.Errorf(tracker.KindProtocol, "the search stops before its total")
		}
		return strconv.Itoa(len(found)), nil
	})
	return found, err
}

// Create does not read the new issue: a failed read would lose its id. The engine confirms it.
func (a *adapter) Create(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	body := map[string]any{"fields": map[string]any{
		"project":     map[string]string{"key": a.options.Project},
		"issuetype":   map[string]string{"name": a.options.IssueType},
		"summary":     text(request.Title),
		"description": a.render(text(request.Body)),
		"labels":      request.Labels,
	}}
	var created struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if _, err := a.client.Do(ctx, http.MethodPost, a.api+"/issue", body, &created); err != nil {
		return tracker.RemoteItem{}, err
	}
	address, err := a.reference(created.ID, created.Key)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	return tracker.RemoteItem{ID: created.ID, URL: address, State: tracker.StateOpen, Fingerprint: request.Fingerprint}, nil
}

// read returns the issue of request with its API path.
func (a *adapter) read(ctx context.Context, request tracker.Request) (string, issue, tracker.RemoteItem, error) {
	id, err := rest.Number(text(request.ID))
	if err != nil {
		return "", issue{}, tracker.RemoteItem{}, err
	}
	path := a.api + "/issue/" + id
	var found issue
	query := "?fields=" + strings.Join(readFields, ",")
	if _, err := a.client.Do(ctx, http.MethodGet, path+query, nil, &found); err != nil {
		return "", issue{}, tracker.RemoteItem{}, err
	}
	item, err := a.item(found)
	return path, found, item, err
}

// current is read for a write: an issue that lost its fingerprint since find is not written to.
func (a *adapter) current(ctx context.Context, request tracker.Request) (string, tracker.RemoteItem, error) {
	path, _, item, err := a.read(ctx, request)
	if err == nil && item.Fingerprint != request.Fingerprint {
		err = tracker.Errorf(tracker.KindInvalid, "the issue no longer holds the fingerprint")
	}
	return path, item, err
}

// Status confirms a create on Data Center, so an issue without the label, which find would
// never list, does not carry the fingerprint.
func (a *adapter) Status(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	_, found, item, err := a.read(ctx, request)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	if !slices.Contains(found.Fields.Labels, request.Label) {
		item.Fingerprint = ""
	}
	return item, nil
}

func (a *adapter) Comment(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	path, item, err := a.current(ctx, request)
	if err != nil {
		return tracker.RemoteItem{}, err
	}
	body := map[string]any{"body": a.render(text(request.Body))}
	if _, err := a.client.Do(ctx, http.MethodPost, path+"/comment", body, nil); err != nil {
		return tracker.RemoteItem{}, err
	}
	return item, nil
}

type transition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	To   struct {
		Category struct {
			Key string `json:"key"`
		} `json:"statusCategory"`
	} `json:"to"`
}

// Reopen runs the configured transition of the workflow.
func (a *adapter) Reopen(ctx context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	path, item, err := a.current(ctx, request)
	// An open issue has nothing to reopen, and its workflow may not offer the transition.
	if err != nil || item.State == tracker.StateOpen {
		return item, err
	}
	var answer struct {
		Transitions []transition `json:"transitions"`
	}
	if _, err := a.client.Do(ctx, http.MethodGet, path+"/transitions", nil, &answer); err != nil {
		return tracker.RemoteItem{}, err
	}
	name := a.options.ReopenTransition
	matches := slices.DeleteFunc(answer.Transitions, func(t transition) bool { return t.Name != name })
	switch {
	case len(matches) != 1:
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindInvalid,
			"the issue offers %d transitions named %q (tracker.jira.reopen_transition), not one", len(matches), name)
	case matches[0].To.Category.Key == "":
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindProtocol, "the transition %q has no status category", name)
	case matches[0].To.Category.Key == "done":
		return tracker.RemoteItem{}, tracker.Errorf(tracker.KindInvalid,
			"the transition %q (tracker.jira.reopen_transition) leads to a done status", name)
	}
	body := map[string]any{"transition": map[string]string{"id": matches[0].ID}}
	if _, err := a.client.Do(ctx, http.MethodPost, path+"/transitions", body, nil); err != nil {
		return tracker.RemoteItem{}, err
	}
	// The issue is not read again: a failed read would hide that the reopen happened.
	item.State = tracker.StateOpen
	return item, nil
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
