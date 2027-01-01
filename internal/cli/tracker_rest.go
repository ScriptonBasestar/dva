package cli

import (
	"os"
	"path/filepath"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
	"github.com/ScriptonBasestar/dva/internal/tracker/github"
	"github.com/ScriptonBasestar/dva/internal/tracker/gitlab"
	"github.com/ScriptonBasestar/dva/internal/tracker/jira"
)

// The REST adapters read their token from the environment of DVA, as the command adapter does.

func newGitHubTracker(c *config.Config) (tracker.Adapter, error) {
	p := c.Tracker.GitHub
	return github.New(github.Options{
		BaseURL: p.BaseURL, Repository: p.Repository, TokenEnv: p.TokenEnv,
		CAFile: trackerFile(c, p.CAFile), InsecureHTTP: p.InsecureHTTP != nil && *p.InsecureHTTP,
		LookupEnv: os.LookupEnv,
	})
}

func newGitLabTracker(c *config.Config) (tracker.Adapter, error) {
	p := c.Tracker.GitLab
	return gitlab.New(gitlab.Options{
		BaseURL: p.BaseURL, Project: p.Project, TokenEnv: p.TokenEnv,
		CAFile: trackerFile(c, p.CAFile), InsecureHTTP: p.InsecureHTTP != nil && *p.InsecureHTTP,
		LookupEnv: os.LookupEnv,
	})
}

// trackerFile resolves a file of the tracker block against the directory of the config.
func trackerFile(c *config.Config, name string) string {
	if name == "" || filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(c.FileDir(), name)
}

func newJiraTracker(c *config.Config) (tracker.Adapter, error) {
	p := c.Tracker.Jira
	return jira.New(jira.Options{
		BaseURL: p.BaseURL, Cloud: p.Deployment == config.TrackerJiraCloud, Project: p.Project,
		IssueType: p.IssueType, TokenEnv: p.TokenEnv, EmailEnv: p.EmailEnv, ReopenTransition: p.ReopenTransition,
		Comments: c.Tracker.OnOpenPolicy() == config.TrackerOnOpenComment,
		Reopens:  c.Tracker.OnClosedPolicy() == config.TrackerOnClosedReopen,
		CAFile:   trackerFile(c, p.CAFile), InsecureHTTP: p.InsecureHTTP != nil && *p.InsecureHTTP,
		LookupEnv: os.LookupEnv,
	})
}
