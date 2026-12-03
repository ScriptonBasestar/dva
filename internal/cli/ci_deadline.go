package cli

import (
	"errors"
	"maps"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// deadlineExitCode is DVA's exit status when the external deadline refused or
// ended work: 124, the timeout(1) convention `dva resource run` already used
// for a timed-out command. dva ci has no distinct timeout status of its own
// (every failure exits 1), so 124 applies to every DVA_DEADLINE failure.
const deadlineExitCode = 124

// externalDeadlineBound marks a CI run whose receipt names the external
// deadline as the binding limit, so the CLI exits deadlineExitCode.
type externalDeadlineBound struct{ err error }

func (e *externalDeadlineBound) Error() string { return e.err.Error() }
func (e *externalDeadlineBound) Unwrap() error { return e.err }

// externalDeadlineFailure reports whether err was a refusal of an expired
// external deadline or work it ended as the binding limit.
func externalDeadlineFailure(err error) bool {
	if _, ok := errors.AsType[*deadline.ExpiredError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*externalDeadlineBound](err); ok {
		return true
	}
	return deadline.Binding(nil, err)
}

// markExternalDeadline wraps a failed CI run's error when its receipt records
// the external deadline as binding; the step error alone may not carry the
// cause through the run's error join.
func markExternalDeadline(report cirun.Report, err error) error {
	if err == nil || report.ExternalDeadline == nil || !report.ExternalDeadline.Binding {
		return err
	}
	return &externalDeadlineBound{err: err}
}

// ciDeadlinePreview is the dry-run view of the caller-owned deadline. Source
// is DVA_DEADLINE or DVA_TIME_BUDGET_SECONDS (converted by this dva at its
// start). Binding reports whether, started now, it would end the run before
// the profile timeout started at the preview time or the end-to-end timeout
// measured from the CI command start. Admission can change which timeout binds.
// Expired means the external deadline would refuse to start.
type ciDeadlinePreview struct {
	Value     string `json:"value"`
	Canonical string `json:"canonical"`
	Source    string `json:"source"`
	Budget    string `json:"budget_seconds,omitempty"`
	Remaining string `json:"remaining"`
	Expired   bool   `json:"expired"`
	Binding   bool   `json:"binding"`
}

// ciExternalDeadlinePreview records the deadline's source in the profile's
// budget_sources (key "deadline") and returns its preview, or nil when the
// caller set none. An unparseable value is an error; an expired one is shown,
// because a dry run starts nothing.
func ciExternalDeadlinePreview(profile *config.CIProfile, now, startedAt time.Time) (*ciDeadlinePreview, error) {
	ext, err := deadline.FromEnvironment()
	if err != nil || ext == nil {
		return nil, err
	}
	sources := maps.Clone(profile.BudgetSources)
	if sources == nil {
		sources = map[string]string{}
	}
	sources["deadline"] = ext.SourceName()
	profile.BudgetSources = sources
	var own time.Time
	var ownSet bool
	if duration, parseErr := time.ParseDuration(profile.Timeout); profile.Timeout != "" && parseErr == nil {
		own, ownSet = now.Add(duration), true
	}
	if duration, parseErr := time.ParseDuration(profile.EndToEndTimeout); profile.EndToEndTimeout != "" && parseErr == nil {
		candidate := startedAt.Add(duration)
		if !ownSet || candidate.Before(own) {
			own, ownSet = candidate, true
		}
	}
	_, _, binding := deadline.Min(own, ownSet, ext)
	return &ciDeadlinePreview{
		Value:     ext.Value,
		Canonical: ext.Canonical(),
		Source:    ext.SourceName(),
		Budget:    ext.Budget,
		Remaining: ext.Remaining(now).String(),
		Expired:   ext.Check(now) != nil,
		Binding:   binding,
	}, nil
}
