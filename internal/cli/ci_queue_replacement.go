package cli

import (
	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// replacementText is the text form of a stored replacement state.
func replacementText(r cirun.QueueReplacement) string {
	if !r.Enabled {
		return "replacement off: " + r.Reason + " (" + r.Message + ")"
	}
	text := "replacement on: " + r.Group + " " + r.Name
	if r.RetainedBy != "" {
		text += ", kept by " + r.RetainedBy
	}
	return text
}

// queueSource is the advisory source branch of the submission that created a
// request. Both fields are absent when it is unknown.
type queueSource struct {
	SourceBranch     string `json:"source_branch,omitempty"`
	SourceBranchFrom string `json:"source_branch_from,omitempty"`
}

func queueSourceOf(r cirun.QueueRequestRecord) queueSource {
	if s := firstQueueSubmitter(r); s != nil {
		return queueSource{s.SourceBranch, s.SourceBranchFrom}
	}
	return queueSource{}
}

func (s queueSource) text() string {
	if s.SourceBranch == "" {
		return "source branch unknown"
	}
	return "source branch " + s.SourceBranch + " from " + s.SourceBranchFrom
}
