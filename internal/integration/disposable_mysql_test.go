package integration

import (
	"database/sql"
	"net/http"
	"os"
	"regexp"
	"testing"

	mysql "github.com/go-sql-driver/mysql"
)

// Mandatory in the database/release profile, whose runner rejects missing fixture
// configuration and any skipped required case. The general no-DB Go sweep does
// not claim this storage gate.
// The issuer must separately prove that the named fresh fixture is owned.
func disposableMySQLFixture(t *testing.T) (*fixture, *sql.DB) {
	t.Helper()
	return disposableMySQLWithBudget(t, 0)
}

func disposableMySQLWithBudget(t *testing.T, managedSlots int) (*fixture, *sql.DB) {
	t.Helper()
	return disposableMySQLWithEdge(t, managedSlots, nil)
}
func disposableMySQLWithEdge(t *testing.T, managedSlots int, edge *processEdge) (*fixture, *sql.DB) {
	t.Helper()
	name := os.Getenv("AUTHOVA_TEST_DISPOSABLE_DATABASE")
	dsn := os.Getenv("AUTHOVA_TEST_MYSQL_DSN")
	if name == "" && dsn == "" && os.Getenv("AUTHOVA_TEST_DATABASE_DIALECT") == "" {
		t.Skip("run the owned database profile for the required storage gate")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil || !regexp.MustCompile(`^authova_quality_[0-9a-f]{12}$`).MatchString(name) || cfg.DBName != name {
		t.Fatal("storage gate requires its isolated MySQL fixture")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal("open isolated disposable store failed")
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error("disposable store close failed")
		}
	})
	if edge != nil {
		return setupWithLoginBudget(t, "mysql", dsn, true, false, "", managedSlots, func(http.Handler) http.Handler { return edge }), db
	}
	return setupWithLoginBudget(t, "mysql", dsn, false, false, "", managedSlots), db
}
