package resourceadmission

// WaitSnapshot contains aggregate state only. It describes an observation,
// not a decision or the reason a particular request is waiting.
type WaitSnapshot struct {
	RunningHeavy, RunningLight, Waiting, Quarantined, Other int
}

// SummarizeWaitStatus omits identifiers and reasons from the private state.
func SummarizeWaitStatus(entries []StatusEntry) (snapshot WaitSnapshot) {
	for _, entry := range entries {
		switch entry.State {
		case "running":
			switch entry.Class {
			case "heavy":
				snapshot.RunningHeavy++
			case "light":
				snapshot.RunningLight++
			default:
				snapshot.Other++
			}
		case "waiting":
			snapshot.Waiting++
		case "quarantined":
			snapshot.Quarantined++
		default:
			snapshot.Other++
		}
	}
	return snapshot
}
