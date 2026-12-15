package cli

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/spf13/cobra"
)

// queueSources summarizes retained submission observations, not executions.
// Empty fields are unknown. Session identifiers are never used as group keys.
type queueSourceKey struct {
	Repository string `json:"repository"`
	Kind       string `json:"kind"`
	Runtime    string `json:"runtime"`
	Host       string `json:"host"`
	Task       string `json:"task"`
	Trigger    string `json:"trigger"`
	Profile    string `json:"profile"`
	Purpose    string `json:"purpose"`
}

type queueSourceGroup struct {
	queueSourceKey
	RetainedSubmissions int `json:"retained_submissions"`
	DistinctRequests    int `json:"distinct_requests"`
	LegacyUnknown       int `json:"legacy_unknown"`
}

type queueSourcesFilter struct {
	Runtime, Host, Task, Profile, Repository string
}

type localQueueCounts struct {
	RepositoryLocalID string         `json:"repository_local_id"`
	Requests          int            `json:"requests"`
	Pending           int            `json:"pending"`
	Running           int            `json:"running"`
	Delayed           int            `json:"pending_24h_or_more"`
	UnknownAge        int            `json:"pending_age_unknown"`
	LastReasons       map[string]int `json:"pending_last_drain_reasons"`
	Classes           map[string]int `json:"pending_estimated_classes"`
	Purposes          map[string]int `json:"pending_original_purposes"`
}

type queueSourcesDocument struct {
	LocalRepositories         []localQueueCounts `json:"local_repositories"`
	Groups                    []queueSourceGroup `json:"groups"`
	MatchingRequests          int                `json:"matching_requests"`
	RetainedSubmissions       int                `json:"retained_submissions"`
	LegacyUnknownRequests     int                `json:"legacy_unknown_requests"`
	DroppedInMatchingRequests uint64             `json:"dropped_in_matching_requests"`
	ExitCode                  int                `json:"exit_code"`
}

func sourceValue(value string) string {
	if value == "" {
		return "unknown"
	}
	return value
}

func firstQueueSubmitter(r cirun.QueueRequestRecord) *cirun.QueueSubmission {
	for i := range r.Submissions {
		if r.Submissions[i].Outcome == "recorded" {
			return &r.Submissions[i]
		}
	}
	return nil
}

func queueSources(records []cirun.QueueRequestRecord, filter queueSourcesFilter) queueSourcesDocument {
	return queueSourcesAt(records, filter, time.Now().UTC())
}

func (c *localQueueCounts) observePending(r *cirun.QueueRequestRecord, now time.Time) {
	c.Pending++
	if r.RequestedAt.IsZero() || r.RequestedAt.After(now) {
		c.UnknownAge++
	} else if now.Sub(r.RequestedAt) >= 24*time.Hour {
		c.Delayed++
	}
	c.LastReasons[cirun.QueueReasonGroup(r.LastDrainReason())]++
	c.Classes[sourceValue(r.EffectiveEstimate().Class)]++
	c.Purposes[sourceValue(r.QueuePurpose)]++
}

func queueSourcesAt(records []cirun.QueueRequestRecord, filter queueSourcesFilter, now time.Time) queueSourcesDocument {
	doc := queueSourcesDocument{Groups: []queueSourceGroup{}, LocalRepositories: []localQueueCounts{}}
	clones := map[string]*localQueueCounts{}
	groups := map[queueSourceKey]*queueSourceGroup{}
	for _, r := range records {
		if filter.Profile != "" && filter.Profile != r.Profile {
			continue
		}
		seen := map[queueSourceKey]bool{}
		matched := false
		add := func(sub cirun.QueueSubmission, legacy bool) {
			key := queueSourceKey{
				Repository: sourceValue(sub.RepositoryID),
				Kind:       sourceValue(sub.Kind), Runtime: sourceValue(sub.Runtime),
				Host: sourceValue(sub.HostID), Task: sourceValue(sub.TaskID),
				Trigger: sourceValue(sub.Trigger), Profile: sourceValue(r.Profile),
				Purpose: sourceValue(sub.QueuePurpose),
			}
			if filter.Repository != "" && filter.Repository != key.Repository ||
				filter.Runtime != "" && filter.Runtime != key.Runtime ||
				filter.Host != "" && filter.Host != key.Host ||
				filter.Task != "" && filter.Task != key.Task {
				return
			}
			matched = true
			group := groups[key]
			if group == nil {
				group = &queueSourceGroup{queueSourceKey: key}
				groups[key] = group
			}
			if !seen[key] {
				group.DistinctRequests++
				seen[key] = true
			}
			if legacy {
				group.LegacyUnknown++
				doc.LegacyUnknownRequests++
			} else {
				group.RetainedSubmissions++
				doc.RetainedSubmissions++
			}
		}
		// A legacy request can acquire new joins; those joins do not identify
		// the original submitter.
		if firstQueueSubmitter(r) == nil {
			add(cirun.QueueSubmission{QueueIntent: r.QueueIntent}, true)
		}
		for _, sub := range r.Submissions {
			add(sub, false)
		}
		if matched {
			id := sourceValue(r.LocalCloneID())
			if clones[id] == nil {
				clones[id] = &localQueueCounts{RepositoryLocalID: id,
					LastReasons: map[string]int{}, Classes: map[string]int{}, Purposes: map[string]int{}}
			}
			counts := clones[id]
			counts.Requests++
			switch r.State {
			case cirun.RequestPending:
				counts.observePending(&r, now)
			case cirun.RequestRunning:
				counts.Running++
			}
			doc.MatchingRequests++
			doc.DroppedInMatchingRequests += r.SubmissionsDropped
		}
	}
	for _, counts := range clones {
		doc.LocalRepositories = append(doc.LocalRepositories, *counts)
	}
	sort.Slice(doc.LocalRepositories, func(i, j int) bool {
		a, b := doc.LocalRepositories[i], doc.LocalRepositories[j]
		if a.Pending != b.Pending {
			return a.Pending > b.Pending
		}
		return a.RepositoryLocalID < b.RepositoryLocalID
	})
	for _, group := range groups {
		doc.Groups = append(doc.Groups, *group)
	}
	sort.Slice(doc.Groups, func(i, j int) bool {
		a, b := doc.Groups[i].queueSourceKey, doc.Groups[j].queueSourceKey
		return fmt.Sprint(a) < fmt.Sprint(b)
	})
	return doc
}

func printQueueSources(cmd *cobra.Command, records []cirun.QueueRequestRecord, filter queueSourcesFilter) error {
	doc := queueSources(records, filter)
	var b strings.Builder
	fmt.Fprintf(&b, "matching requests=%d retained submissions=%d legacy unknown=%d dropped in matching requests=%d",
		doc.MatchingRequests, doc.RetainedSubmissions, doc.LegacyUnknownRequests, doc.DroppedInMatchingRequests)
	for _, clone := range doc.LocalRepositories {
		fmt.Fprintf(&b, "\nlocal=%.12s pending=%d running=%d requests=%d",
			clone.RepositoryLocalID, clone.Pending, clone.Running, clone.Requests)
		if clone.Pending > 0 {
			fmt.Fprintf(&b, " pending_24h=%d age_unknown=%d reasons=%v classes=%v original_purposes=%v",
				clone.Delayed, clone.UnknownAge, clone.LastReasons, clone.Classes, clone.Purposes)
		}
	}
	for _, group := range doc.Groups {
		fmt.Fprintf(&b, "\nrepository=%s kind=%s runtime=%s host=%s task=%s trigger=%s profile=%s purpose=%s submissions=%d requests=%d legacy_unknown=%d",
			group.Repository, group.Kind, group.Runtime, group.Host, group.Task, group.Trigger, group.Profile, group.Purpose,
			group.RetainedSubmissions, group.DistinctRequests, group.LegacyUnknown)
	}
	return printRequestDocument(cmd.OutOrStdout(), doc, b.String(), 0)
}
