package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
)

// Fault injection tests transaction ownership when a driver cannot confirm commit.
// Real server isolation and rollback behavior are tested separately on MySQL.
type commitFaultDriver struct{}
type commitFaultConn struct{}
type commitFaultTx struct{}

var commitFaultCalls atomic.Int32
var errCommitTransport = errors.New("injected connection loss during commit")

func (commitFaultDriver) Open(string) (driver.Conn, error) { return commitFaultConn{}, nil }
func (commitFaultConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (commitFaultConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	return absentOrganizationCommitProbe(ctx, query, args, "app")
}
func (commitFaultConn) Close() error              { return nil }
func (commitFaultConn) Begin() (driver.Tx, error) { return commitFaultTx{}, nil }
func (commitFaultConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return commitFaultTx{}, nil
}
func (commitFaultTx) Commit() error   { commitFaultCalls.Add(1); return errCommitTransport }
func (commitFaultTx) Rollback() error { return nil }
func init()                           { sql.Register("authova-commit-fault", commitFaultDriver{}) }

func TestUnknownWriteCommitNeverReplays(t *testing.T) {
	db, err := sql.Open("authova-commit-fault", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: db, dialect: "mysql"}
	for _, write := range []bool{true, false} {
		commitFaultCalls.Store(0)
		callbacks := 0
		err = store.transaction(context.Background(), "app", write, func(*tx) error { callbacks++; return nil })
		if !errors.Is(err, errCommitTransport) {
			t.Fatal("lost original commit cause", err)
		}
		if callbacks != 1 || commitFaultCalls.Load() != 1 {
			t.Fatal("transaction automatically replayed")
		}
		if write && !errors.Is(err, domain.ErrCommitUnknown) {
			t.Fatal("unknown write commit reported as retryable/success", err)
		}
		if !write && errors.Is(err, domain.ErrCommitUnknown) {
			t.Fatal("read commit incorrectly classified as unknown write")
		}
	}
}

func TestCallbackFailureNeverCommits(t *testing.T) {
	db, err := sql.Open("authova-commit-fault", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := &Store{db: db, dialect: "mysql"}
	commitFaultCalls.Store(0)
	rejected := errors.New("abort without commit")
	err = store.transaction(context.Background(), "app", true, func(*tx) error { return rejected })
	if !errors.Is(err, rejected) || commitFaultCalls.Load() != 0 {
		t.Fatal("failed callback committed", err)
	}
}

// Force connection reuse after both write outcomes. A concurrent writer
// advances the committed value while the read snapshot must stay unchanged.
func TestReadSnapshotAfterWriteMySQL(t *testing.T) {
	s, dsn := emptyMySQLFixture(t, "mysql")
	ctx := t.Context()
	s.db.SetMaxOpenConns(1)
	other, err := Open(ctx, "mysql", dsn, s.baseURL, s.vault, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err = other.db.ExecContext(ctx, "CREATE TABLE snapshot_probe (id INT PRIMARY KEY, n INT NOT NULL) ENGINE=InnoDB"); err != nil {
		t.Fatal(err)
	}
	if _, err = other.db.ExecContext(ctx, "INSERT INTO snapshot_probe VALUES(1,0)"); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("intentional rollback")
	for _, outcome := range []error{nil, rollback} {
		err = s.transaction(ctx, "", true, func(tx *tx) error {
			if err := tx.exec("UPDATE snapshot_probe SET n=n+1 WHERE id=1"); err != nil {
				return err
			}
			return outcome
		})
		if !errors.Is(err, outcome) {
			t.Fatal("unexpected write result", err)
		}
		err = s.transaction(ctx, "", false, func(tx *tx) error {
			var before, after int
			const read = "SELECT n FROM snapshot_probe WHERE id=1"
			if e := tx.one(read).Scan(&before); e != nil {
				return e
			}
			if _, e := other.db.ExecContext(ctx, "UPDATE snapshot_probe SET n=n+1 WHERE id=1"); e != nil {
				return e
			}
			if e := tx.one(read).Scan(&after); e != nil {
				return e
			}
			if before != after {
				return errors.New("read snapshot changed")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
