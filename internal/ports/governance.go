package ports

import (
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

// Rules limit existing administrators. A rule never grants App membership.
type Rule struct {
	Principal string `json:"principal"`
	Profile   string `json:"profile"`
	Expires   int64  `json:"expires"`
	Revision  int64  `json:"revision"`
}

type Work struct {
	ID                string
	Kind              domain.WorkKind
	State             domain.WorkState
	Revision, Expires int64
	Payload           []byte
}

// Fetch one extra fact to determine completion without a count query.
const MaxReportRowsPerBatch = 5000
const ReportAppPageSize = 50

type AccountFact struct {
	ID                          string
	Created                     int64
	Disabled, MFA, Risk, Appeal bool
}

// WorkList fetches one extra row to detect the next page without a count.
const WorkPageSize = 20

type WorkFilter struct {
	Before                string
	Now                   int64
	Maker                 string
	Platform, ReviewsOnly bool
}

// ReportWorkerTx only exposes queue progress and the projections needed
// for reports. Directory, membership and user mutations require a full writer.
type ReportWorkerTx interface {
	ReportBatchTx
	DeferWork(id string, revision, untilMicros int64) error
}

// ReportBatchTx limits a worker to one application and one checkpoint.
// Callers keep authority checks, projection reads and persistence in the same transaction.
type ReportBatchTx interface {
	App() (domain.App, error)
	reportCheckpoint
	Audit(domain.Audit) error
}

type reportCheckpoint interface {
	Rule(string, bool) (Rule, error)
	CurrentManager(string, bool) (string, error)
	NextWork(now time.Time) (Work, error)
	AccountFacts(after string, from, to int64, limit int) ([]AccountFact, error)
	SaveWork(Work) error
}

type GovernanceTx interface {
	reportCheckpoint
	SaveRule(Rule) error
	Work(id string, lock bool) (Work, error)
	WorkList(WorkFilter) ([]Work, error)
	ActiveReports(now int64) (int, error)
	DeferWork(id string, revision, untilMicros int64) error
}
