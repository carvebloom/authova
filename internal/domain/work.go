package domain

type WorkState string

const (
	Pending   WorkState = "pending"
	Approved  WorkState = "approved"
	Rejected  WorkState = "rejected"
	Queued    WorkState = "queued"
	Paused    WorkState = "paused"
	Completed WorkState = "completed"
	Canceled  WorkState = "canceled"
)

func (s WorkState) ValidFor(kind string) bool {
	switch kind {
	case "review":
		return s == Pending || s == Approved || s == Rejected || s == Canceled
	case "export":
		return s == Queued || s == Paused || s == Completed || s == Canceled
	}
	return false
}

// Transition covers operator actions. Only the report worker can complete an export.
func (s WorkState) Transition(action string) (WorkState, error) {
	switch action {
	case "approve":
		if s == Pending {
			return Approved, nil
		}
	case "reject":
		if s == Pending {
			return Rejected, nil
		}
	case "cancel":
		if s == Pending || s == Queued || s == Paused {
			return Canceled, nil
		}
	case "pause":
		if s == Queued {
			return Paused, nil
		}
	case "resume":
		if s == Paused {
			return Queued, nil
		}
	default:
		return s, ErrInvalid
	}
	return s, ErrConflict
}
