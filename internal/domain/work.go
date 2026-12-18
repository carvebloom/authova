package domain

type WorkKind string
type WorkAction string
type WorkState string

const (
	WorkReview WorkKind = "review"
	WorkExport WorkKind = "export"

	RequestExport WorkAction = "export"
	ApproveWork   WorkAction = "approve"
	RejectWork    WorkAction = "reject"
	CancelWork    WorkAction = "cancel"
	PauseWork     WorkAction = "pause"
	ResumeWork    WorkAction = "resume"
)

const (
	Pending   WorkState = "pending"
	Approved  WorkState = "approved"
	Rejected  WorkState = "rejected"
	Queued    WorkState = "queued"
	Paused    WorkState = "paused"
	Completed WorkState = "completed"
	Canceled  WorkState = "canceled"
)

func (s WorkState) ValidFor(kind WorkKind) bool {
	switch kind {
	case WorkReview:
		return s == Pending || s == Approved || s == Rejected || s == Canceled
	case WorkExport:
		return s == Queued || s == Paused || s == Completed || s == Canceled
	}
	return false
}

// Transition covers operator actions. Only the report worker can complete an export.
func (s WorkState) Transition(action WorkAction) (WorkState, error) {
	switch action {
	case ApproveWork:
		if s == Pending {
			return Approved, nil
		}
	case RejectWork:
		if s == Pending {
			return Rejected, nil
		}
	case CancelWork:
		if s == Pending || s == Queued || s == Paused {
			return Canceled, nil
		}
	case PauseWork:
		if s == Queued {
			return Paused, nil
		}
	case ResumeWork:
		if s == Paused {
			return Queued, nil
		}
	default:
		return s, ErrInvalid
	}
	return s, ErrConflict
}
