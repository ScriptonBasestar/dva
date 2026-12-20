package cli

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestPendingPressureScopes(t *testing.T) {
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, CommonDir: "/repo", Top: "/one", RelPath: ".", Profile: "full", Head: "a"}
	records := []cirun.QueueRequestRecord{r}
	r.Top = "/two"
	records = append(records, r)
	for _, head := range []string{"b", "c"} {
		r.Head = head
		records = append(records, r)
	}
	for _, change := range []func(*cirun.QueueRequestRecord){
		func(r *cirun.QueueRequestRecord) { r.CommonDir = "/another" },
		func(r *cirun.QueueRequestRecord) { r.Base = "b" },
		func(r *cirun.QueueRequestRecord) { r.Profile = "commit" },
		func(r *cirun.QueueRequestRecord) { r.RelPath = "app" },
		func(r *cirun.QueueRequestRecord) { r.Subproject = "app" },
		func(r *cirun.QueueRequestRecord) { r.Head = "" },
		func(r *cirun.QueueRequestRecord) { r.State = cirun.RequestRunning },
		func(r *cirun.QueueRequestRecord) { r.State = cirun.RequestPass },
	} {
		other := r
		change(&other)
		records = append(records, other)
	}
	got := queueSummary(records, time.Now()).Pressure
	want := queuePressure{Scopes: 6, MultiHeadScopes: 1, DistinctHeads: 8, SameHeadAdditional: 1, MissingIdentity: 1}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
