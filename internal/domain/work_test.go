package domain

import "testing"

func TestWorkTransitions(t *testing.T) {
	allowed := map[WorkState]map[WorkAction]WorkState{Pending: {"approve": Approved, "reject": Rejected, "cancel": Canceled}, Queued: {"pause": Paused, "cancel": Canceled}, Paused: {"resume": Queued, "cancel": Canceled}}
	for _, state := range []WorkState{Pending, Approved, Rejected, Canceled, Queued, Paused, Completed, "unknown"} {
		for _, action := range []WorkAction{"approve", "reject", "cancel", "pause", "resume", "complete"} {
			got, err := state.Transition(action)
			want, ok := allowed[state][action]
			if ok && (got != want || err != nil) || !ok && (got != state || err == nil) {
				t.Errorf("%s/%s: %s %v", state, action, got, err)
			}
		}
	}
	if Pending.ValidFor("export") || Queued.ValidFor("review") || Canceled.ValidFor("unknown") {
		t.Fatal("invalid kind/state")
	}
}
