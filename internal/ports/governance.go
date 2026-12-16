package ports

import "github.com/carvebloom/authova/internal/domain"

// Rules limit existing administrators. A rule never grants App membership.
type Rule struct {
	Principal string `json:"principal"`
	Profile   string `json:"profile"`
	Expires   int64  `json:"expires"`
	Revision  int64  `json:"revision"`
}

type Work struct {
	ID, Kind          string
	State             domain.WorkState
	Revision, Expires int64
	Payload           []byte
}

type AccountFact struct {
	ID                          string
	Created                     int64
	Disabled, MFA, Risk, Appeal bool
}

type WorkFilter struct {
	Before                string
	Now                   int64
	Maker                 string
	Platform, ReviewsOnly bool
}
type GovernanceTx interface {
	Rule(principal string, lock bool) (Rule, error)
	SaveRule(Rule) error
	Work(id string, lock bool) (Work, error)
	WorkList(WorkFilter) ([]Work, error)
	ActiveReports(now int64) (int, error)
	NextWork(now int64) (Work, error)
	SaveWork(Work) error
	DeferWork(id string, revision, untilMicros int64) error
	AccountFacts(after string, from, to int64, limit int) ([]AccountFact, error)
	CurrentManager(id string, platform bool) (string, error)
}
