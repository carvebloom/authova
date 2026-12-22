package ports

import (
	"context"

	"github.com/carvebloom/authova/internal/domain"
)

const MaxDashboardApps = 20
const MaxDashboardEvents = 6

// DashboardWindow bounds the projection period and the six recent events per App.
// All timestamps use seconds; From <= Since <= To <= At < To+86400.
type DashboardWindow struct {
	From, To, Since, At int64
}

// DashboardSummary contains only facts required to render a console report.
// Recent is internal: the application serializes only timestamp and action.
type DashboardSummary struct {
	Counters map[int64]map[string]int
	Sessions int
	Recent   []domain.Audit
}

// DashboardBatchStore is an optional platform-only read capability. One callback
// owns one primary REPEATABLE READ read-only transaction. Neither the transaction
// nor its readers may escape. A second call establishes a fresh authority snapshot.
// IDs bound the data callback; nil permits an authority-only transaction.
// Implementations must retain the caller lane's admission policy. Stores without
// this capability retain the ordinary scoped Dashboard path.
type DashboardBatchStore interface {
	ReadDashboardBatch(context.Context, []string, func(DashboardBatchTx) error) error
}

// DashboardBatchTx must recheck the current management session and platform
// operator before DashboardSummaries is called. No App identifier widens authority.
type DashboardBatchTx interface {
	ManagementOperator(string, bool) (domain.Operator, error)
	DashboardSummaries([]string, DashboardWindow) (map[string]DashboardSummary, error)
}
