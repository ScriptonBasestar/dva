package cirun

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// QueueFollowup identifies a retained request without its checkout, submitter,
// log or configuration. Binding identifies this snapshot, including live states.
type QueueFollowup struct {
	RequestID   string    `json:"request_id"`
	Head        string    `json:"head"`
	Profile     string    `json:"profile"`
	State       string    `json:"state"`
	RequestedAt time.Time `json:"requested_at"`
	Binding     string    `json:"binding"`
	Outcome     string    `json:"outcome"`
}

// Followups reads the current clone's retained requests in intake order. The
// canonical common directory survives removal of a submitting worktree.
func (s RequestStore) Followups(ctx context.Context, root string) ([]QueueFollowup, error) {
	out, err := requestGitOutput(localQueueContext(ctx), root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, fmt.Errorf("locate Git common directory: %w", err)
	}
	common, err := canonicalPath(strings.TrimSuffix(out, "\n"))
	if err != nil {
		return nil, fmt.Errorf("resolve Git common directory: %w", err)
	}
	records, err := s.List(true)
	if err != nil {
		return nil, err
	}
	rows := make([]QueueFollowup, 0)
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if record.CommonDir != common {
			continue
		}
		row, err := s.followup(record.ID, common)
		if errors.Is(err, ErrUnknownRequest) {
			// Retention removed this request since List.
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// Read each selected record and its direct receipt together under the shared
// lock. A replacement can never establish the outcome of the original request.
func (s RequestStore) followup(id, common string) (QueueFollowup, error) {
	var binding string
	var result QueueDiagnostics
	rec, err := s.bound(id, &binding, &result)
	if err != nil && (!errors.Is(err, ErrResultUnavailable) || binding == "") {
		return QueueFollowup{}, err
	}
	if rec.CommonDir != common || !config.IsCIName(rec.Profile) ||
		(!hexObjectName["sha1"].MatchString(rec.Head) && !hexObjectName["sha256"].MatchString(rec.Head)) {
		return QueueFollowup{}, ErrResultUnavailable
	}
	row := QueueFollowup{
		RequestID: rec.ID, Head: rec.Head, Profile: rec.Profile, State: rec.State,
		RequestedAt: rec.RequestedAt.UTC(), Binding: binding, Outcome: "unavailable",
	}
	switch rec.State {
	case RequestPending, RequestRunning:
		row.Outcome = ""
	case RequestPass, RequestFail:
		if err == nil {
			row.Outcome = result.Outcome
		}
	case RequestCancelled:
		row.Outcome = "canceled"
		if rec.ReplacementID() != "" {
			row.Outcome = "superseded"
		}
	case RequestSkipped, RequestUnknown:
	default:
		return QueueFollowup{}, ErrResultUnavailable
	}
	return row, nil
}
