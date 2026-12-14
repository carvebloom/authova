package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
)

// This intentionally retains the old no-query fixture behavior. It proves that
// an unsupported organization lock fails before either callback or commit.
type organizationProbeFailure struct {
	inner                        driver.Conn
	query                        string
	prepares, commits, rollbacks int
	cause                        error
}

func (p *organizationProbeFailure) Connect(context.Context) (driver.Conn, error) {
	return &organizationProbeFailureConn{Conn: p.inner, probe: p}, nil
}
func (p *organizationProbeFailure) Driver() driver.Driver { return organizationProbeFailureDriver{p} }

type organizationProbeFailureDriver struct{ probe *organizationProbeFailure }

func (d organizationProbeFailureDriver) Open(string) (driver.Conn, error) {
	return d.probe.Connect(context.Background())
}

type organizationProbeFailureConn struct {
	driver.Conn
	probe *organizationProbeFailure
}

func (c *organizationProbeFailureConn) Prepare(q string) (driver.Stmt, error) {
	c.probe.prepares++
	c.probe.query = q
	stmt, err := c.Conn.Prepare(q)
	c.probe.cause = err
	return stmt, err
}
func (c *organizationProbeFailureConn) BeginTx(ctx context.Context, o driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, o)
	if err != nil {
		return nil, err
	}
	return &organizationProbeFailureTx{Tx: tx, probe: c.probe}, nil
}

type organizationProbeFailureTx struct {
	driver.Tx
	probe *organizationProbeFailure
}

func (t *organizationProbeFailureTx) Commit() error   { t.probe.commits++; return t.Tx.Commit() }
func (t *organizationProbeFailureTx) Rollback() error { t.probe.rollbacks++; return t.Tx.Rollback() }

const organizationCommitProbeSQL = "SELECT `organizations`.`id`, `organizations`.`app_id`, `organizations`.`slug`, `organizations`.`name`, `organizations`.`status`, `organizations`.`config_version` FROM `organizations` WHERE `organizations`.`app_id` = ? LIMIT 2 FOR UPDATE"

func TestOrganizationProbeFailurePreventsCallbackAndCommit(t *testing.T) {
	for _, which := range []string{"commit-fault", "diagnostic-fault"} {
		t.Run(which, func(t *testing.T) {
			var conn driver.Conn = commitFaultConn{}
			if which == "diagnostic-fault" {
				conn = &failingCommitConn{connector: &failingCommitConnector{cause: errors.New("commit sentinel")}}
			}
			probe := &organizationProbeFailure{inner: conn}
			db := sql.OpenDB(probe)
			defer db.Close()
			s := &Store{db: db, dialect: "mysql"}
			calls := 0
			err := s.transaction(context.Background(), "app", true, func(*tx) error { calls++; return nil })
			if probe.prepares != 1 || probe.query != organizationCommitProbeSQL || probe.cause == nil || !errors.Is(err, probe.cause) {
				t.Fatal("organization query did not preserve unsupported-driver cause")
			}
			if calls != 0 || probe.commits != 0 || probe.rollbacks != 1 {
				t.Fatal("lock failure reached callback/commit or escaped rollback")
			}
		})
	}
}

// These old transaction fault fixtures represent an App with no Organization.
// Accept only the exact bounded lookup required before its write callback.
// Do not add ExecContext or a generic successful SELECT/statement fallback.
func absentOrganizationCommitProbe(ctx context.Context, query string, args []driver.NamedValue, app string) (driver.Rows, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if query != organizationCommitProbeSQL || len(args) != 1 || args[0].Ordinal != 1 || args[0].Name != "" || args[0].Value != app {
		return nil, errors.New("fixture rejects unsupported organization probe")
	}
	return absentOrganizationCommitRows{}, nil
}

type absentOrganizationCommitRows struct{}

func (absentOrganizationCommitRows) Columns() []string {
	return []string{"id", "app_id", "slug", "name", "status", "config_version"}
}
func (absentOrganizationCommitRows) Close() error              { return nil }
func (absentOrganizationCommitRows) Next([]driver.Value) error { return io.EOF }

func TestCommitFaultDriversOnlyAcceptExactOrganizationProbe(t *testing.T) {
	drivers := []struct {
		name, app string
		conn      driver.Conn
	}{
		{"commit-fault", "app", commitFaultConn{}},
		{"diagnostic-fault", "fixture-app", &failingCommitConn{connector: &failingCommitConnector{}}},
	}
	for _, d := range drivers {
		t.Run(d.name, func(t *testing.T) {
			query := d.conn.(driver.QueryerContext)
			args := []driver.NamedValue{{Ordinal: 1, Value: d.app}}
			rows, err := query.QueryContext(context.Background(), organizationCommitProbeSQL, args)
			if err != nil {
				t.Fatal("required organization probe refused")
			}
			if len(rows.Columns()) != 6 || rows.Next(make([]driver.Value, 6)) != io.EOF || rows.Close() != nil {
				t.Fatal("probe did not model absent organization")
			}
			cases := []struct {
				sql  string
				args []driver.NamedValue
			}{
				{"SELECT 1", args},
				{strings.Replace(organizationCommitProbeSQL, " FOR UPDATE", "", 1), args},
				{strings.Replace(organizationCommitProbeSQL, "LIMIT 2", "LIMIT 3", 1), args},
				{organizationCommitProbeSQL + "; DELETE FROM organizations", args},
				{organizationCommitProbeSQL, nil},
				{organizationCommitProbeSQL, []driver.NamedValue{{Ordinal: 1, Value: "another-app"}}},
				{organizationCommitProbeSQL, []driver.NamedValue{{Ordinal: 1, Value: []byte(d.app)}}},
				{organizationCommitProbeSQL, []driver.NamedValue{{Ordinal: 2, Value: d.app}}},
				{organizationCommitProbeSQL, []driver.NamedValue{{Ordinal: 1, Name: "app", Value: d.app}}},
				{organizationCommitProbeSQL, append(args, driver.NamedValue{Ordinal: 2, Value: d.app})},
			}
			for _, c := range cases {
				if got, err := query.QueryContext(context.Background(), c.sql, c.args); err == nil || got != nil {
					t.Fatal("unexpected SQL or App binding accepted")
				}
			}
			if stmt, err := d.conn.Prepare("UPDATE organizations SET status='disabled'"); stmt != nil || err == nil {
				t.Fatal("fixture permitted unrelated statement")
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := query.QueryContext(ctx, organizationCommitProbeSQL, args); !errors.Is(err, context.Canceled) {
				t.Fatal("probe ignored cancellation")
			}
		})
	}
}
