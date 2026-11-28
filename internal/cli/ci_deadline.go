package cli

import (
	"maps"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// ciDeadlinePreview is the dry-run view of the caller-owned DVA_DEADLINE.
// Binding reports whether, started now, DVA_DEADLINE would end the run before
// the profile timeout does; Expired means a real run would refuse to start.
type ciDeadlinePreview struct {
	Value     string `json:"value"`
	Canonical string `json:"canonical"`
	Remaining string `json:"remaining"`
	Expired   bool   `json:"expired"`
	Binding   bool   `json:"binding"`
}

// ciExternalDeadlinePreview records DVA_DEADLINE in the profile's
// budget_sources (key "deadline") and returns its preview, or nil when the
// caller set none. An unparseable value is an error; an expired one is shown,
// because a dry run starts nothing.
func ciExternalDeadlinePreview(profile *config.CIProfile, now time.Time) (*ciDeadlinePreview, error) {
	ext, err := deadline.FromEnvironment()
	if err != nil || ext == nil {
		return nil, err
	}
	sources := maps.Clone(profile.BudgetSources)
	if sources == nil {
		sources = map[string]string{}
	}
	sources["deadline"] = deadline.Source
	profile.BudgetSources = sources
	var own time.Time
	timeout, parseErr := time.ParseDuration(profile.Timeout)
	ownSet := profile.Timeout != "" && parseErr == nil
	if ownSet {
		own = now.Add(timeout)
	}
	_, _, binding := deadline.Min(own, ownSet, ext)
	return &ciDeadlinePreview{
		Value:     ext.Value,
		Canonical: ext.Canonical(),
		Remaining: ext.Remaining(now).String(),
		Expired:   ext.Check(now) != nil,
		Binding:   binding,
	}, nil
}
