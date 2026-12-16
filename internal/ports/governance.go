package ports

// Rules limit existing administrators. A rule never grants App membership.
type Rule struct {
	Principal string `json:"principal"`
	Profile   string `json:"profile"`
	Expires   int64  `json:"expires"`
	Revision  int64  `json:"revision"`
}

type Work struct {
	ID, Kind, State   string
	Revision, Expires int64
	Payload           []byte
}

type AccountFact struct {
	ID                          string
	Created                     int64
	Disabled, MFA, Risk, Appeal bool
}

type GovernanceTx interface {
	Rule(principal string, lock bool) (Rule, error)
	SaveRule(Rule) error
	Work(id string, lock bool) (Work, error)
	WorkList(before string, now int64) ([]Work, error)
	ActiveReports() (int, error)
	NextWork(now int64) (Work, error)
	SaveWork(Work) error
	AccountFacts(after string, from, to int64, limit int) ([]AccountFact, error)
	CurrentManager(id string, platform bool) (string, error)
}
