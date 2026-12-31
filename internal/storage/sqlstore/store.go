// Package sqlstore implements the domain repository contract for MySQL.
// The SQL helpers are private; application code never supplies a table or predicate.
package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/carvebloom/authova/internal/diagnostic"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/app"
	migrationcatalog "github.com/carvebloom/authova/internal/migrations"
	"github.com/carvebloom/authova/internal/observability"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/secure"
	mysql "github.com/go-sql-driver/mysql"

	"go.opentelemetry.io/otel/attribute"
)

var migrations = migrationcatalog.Files

// now supplies wall time for persisted facts. Elapsed time and cancellation
// always use the real monotonic clock. Tests may inject a clock before use.
func (s *Store) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

type Store struct {
	introspection      atomic.Pointer[sql.Stmt]
	userinfo           atomic.Pointer[sql.Stmt]
	routeReader        *ent.AppClient
	clock              func() time.Time
	ObserveTransaction func(bool, time.Duration, error)
	Admission          *resource.Manager
	db                 *sql.DB
	dialect, baseURL   string
	vault              *secure.Vault
	clientCacheMu      sync.Mutex
	clientCache        map[string]parsedClient
	clientCacheBytes   int
}

func Open(ctx context.Context, dialect, dsn, baseURL string, vault *secure.Vault, maxConnections int) (*Store, error) {
	if dialect != "mysql" {
		return nil, fmt.Errorf("unsupported database: %s", dialect)
	}

	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, errors.New("invalid MySQL connection configuration")
	}
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	if v, ok := cfg.Params["autocommit"]; ok && v != "1" && v != "true" {
		return nil, errors.New("MySQL autocommit must be enabled")
	}
	if v, ok := cfg.Params["transaction_isolation"]; ok && v != "'REPEATABLE-READ'" {
		return nil, errors.New("MySQL session isolation must be REPEATABLE-READ")
	}
	if _, ok := cfg.Params["tx_isolation"]; ok {
		return nil, errors.New("legacy MySQL tx_isolation overrides are not supported")
	}
	// Single-statement authority snapshots must never inherit a retained
	// transaction from a server configured with autocommit disabled.
	cfg.Params["autocommit"] = "1"
	cfg.Params["transaction_isolation"] = "'REPEATABLE-READ'"
	dsn = cfg.FormatDSN()

	db, e := sql.Open("mysql", dsn)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(maxConnections)
	db.SetMaxIdleConns(maxConnections)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)
	s := &Store{db: db, dialect: dialect, baseURL: strings.TrimRight(baseURL, "/"), vault: vault}
	s.routeReader = s.newRouteReader()
	connect, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if e = db.PingContext(connect); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func (s *Store) Close() error {
	var err error
	if stmt := s.introspection.Load(); stmt != nil {
		err = stmt.Close()
	}
	if stmt := s.userinfo.Load(); stmt != nil {
		err = errors.Join(err, stmt.Close())
	}
	return errors.Join(err, s.db.Close())
}
func (s *Store) Health(ctx context.Context) error { return s.db.PingContext(ctx) }
func (s *Store) Stats() ports.PoolStats {
	stats := s.db.Stats()
	return ports.PoolStats{MaxOpen: stats.MaxOpenConnections, Open: stats.OpenConnections, InUse: stats.InUse, Idle: stats.Idle, WaitCount: stats.WaitCount, WaitSeconds: stats.WaitDuration.Seconds()}
}
func (s *Store) Dialect() string { return s.dialect }
func (s *Store) CheckRuntime(ctx context.Context) error {

	var role string
	if e := s.db.QueryRowContext(ctx, "SELECT CURRENT_ROLE()").Scan(&role); e != nil {
		return e
	}
	if role != "NONE" {
		return errors.New("MySQL runtime requires explicit DML grants without active roles")
	}
	rows, e := s.db.QueryContext(ctx, "SHOW GRANTS FOR CURRENT_USER")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var grant string
		if e = rows.Scan(&grant); e != nil {
			return e
		}
		if !safeMySQLGrant(grant) {
			return errors.New("MySQL runtime requires only explicit scoped SELECT, INSERT, UPDATE, DELETE grants")
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}

	if err := s.CheckWriter(ctx); err != nil {
		return err
	}
	names, e := migrationcatalog.Names(s.dialect)
	if e != nil {
		return e
	}
	for index, name := range names {
		data, e := migrations.ReadFile("sql/" + s.dialect + "/" + name)
		if e != nil {
			return e
		}
		hash := sha256.Sum256(data)
		var recorded string
		if e = s.db.QueryRowContext(ctx, "SELECT checksum FROM authova_migration_history WHERE version=?", index+1).Scan(&recorded); e != nil {
			return e
		}
		if recorded != hex.EncodeToString(hash[:]) {
			return errors.New("runtime migration checksum mismatch")
		}
	}
	return nil
}

func safeMySQLGrant(grant string) bool {
	upper := strings.ToUpper(grant)
	end := strings.Index(upper, " ON ")
	if end < 0 || !strings.HasPrefix(upper, "GRANT ") || strings.Contains(upper, "WITH GRANT OPTION") {
		return false
	}
	for _, privilege := range strings.Split(upper[len("GRANT "):end], ",") {
		privilege = strings.TrimSpace(privilege)
		if privilege != "USAGE" && privilege != "SELECT" && privilege != "INSERT" && privilege != "UPDATE" && privilege != "DELETE" {
			return false
		}
		if privilege != "USAGE" && strings.HasPrefix(upper[end:], " ON *.* ") {
			return false
		}
	}
	return true
}

type directoryLock uint8

const (
	exclusiveDirectory directoryLock = iota
	sharedDirectory
)

func (s *Store) transaction(ctx context.Context, app string, write bool, fn func(*tx) error) error {
	return s.runTransaction(ctx, app, write, exclusiveDirectory, fn)
}

func (s *Store) runTransaction(ctx context.Context, app string, write bool, lock directoryLock, fn func(*tx) error) (err error) {
	started := time.Now()
	ctx, span := observability.Start(ctx, "db.transaction", attribute.String("db.system.name", s.dialect), attribute.Bool("db.transaction.write", write))
	defer func() {
		if err != nil && ctx.Err() != nil && !diagnostic.Has(err, ctx.Err()) {
			err = errors.Join(err, ctx.Err())
		}
		observability.End(span, err)
		if s.ObserveTransaction != nil {
			s.ObserveTransaction(write, time.Since(started), err)
		}
	}()
	// Open pins REPEATABLE-READ on every pooled connection. MySQL's
	// per-transaction write override expires at commit or rollback, so
	// reads do not need a second SET TRANSACTION round trip.
	level := sql.LevelDefault
	if write {
		level = sql.LevelReadCommitted
	}
	t, e := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: level, ReadOnly: !write})
	if e != nil {
		return classify(e, "begin")
	}
	defer func() {
		if e := t.Rollback(); e != nil && !errors.Is(e, sql.ErrTxDone) {
			err = diagnostic.Combine(err, e, false)
			diagnostic.Log(ctx, "storage", "rollback", err)
		}
	}()

	u := &tx{store: s, sql: t, ctx: ctx, app: app, write: write}
	// All scoped views retain the same SQL transaction and write capability.
	// Lazily install the driver and mutation hooks once per transaction.
	u.entityClient = sync.OnceValue(u.newEntityClient)
	if write && app != "" {
		if e = u.lockOrganization(lock); e != nil {
			return e
		}
	}
	if e = fn(u); e != nil {
		return e
	}
	if e = t.Commit(); e != nil {
		if !write {
			return classify(e)
		}
		return storageError(e, "commit", domain.ErrCommitUnknown)
	}
	return nil
}
func (s *Store) App(ctx context.Context, scope domain.Scope, write bool, fn func(ports.AppTx) error) error {
	return s.appTransaction(ctx, scope, write, exclusiveDirectory, fn)
}

// ReportBatch keeps policy stable through the checkpoint without excluding
// unrelated exchanges. A narrow wrapper prevents widening to AppTx by assertion.
func (s *Store) ReportBatch(ctx context.Context, scope domain.Scope, fn func(ports.ReportWorkerTx) error) error {
	return s.appTransaction(ctx, scope, true, sharedDirectory, func(t ports.AppTx) error {
		return fn(struct{ ports.ReportWorkerTx }{t})
	})
}

func (s *Store) TokenExchange(ctx context.Context, scope domain.Scope, fn func(ports.AppTx) error) error {
	return s.appTransaction(ctx, scope, true, sharedDirectory, fn)
}

func (s *Store) appTransaction(ctx context.Context, scope domain.Scope, write bool, lock directoryLock, fn func(ports.AppTx) error) error {
	if scope.ID() == "" {
		return domain.ErrForbidden
	}
	if s.Admission != nil {
		release, err := s.Admission.Acquire(ctx, scope.ID(), resource.Database)
		if err != nil {
			return err
		}
		defer release()
	}
	return s.runTransaction(ctx, scope.ID(), write, lock, func(t *tx) error { return fn(t) })
}
func (s *Store) Platform(ctx context.Context, write bool, fn func(ports.PlatformTx) error) error {
	return s.platformTransaction(ctx, write, func(t *platformTx) error { return fn(t) })
}

func (s *Store) platformTransaction(ctx context.Context, write bool, fn func(*platformTx) error) error {
	if s.Admission != nil {
		release, err := s.Admission.Acquire(ctx, "", resource.Database)
		if err != nil {
			return err
		}
		defer release()
	}
	return s.transaction(ctx, "", write, func(t *tx) error { return fn(&platformTx{t}) })
}
func (s *Store) RouteApp(ctx context.Context, key string) (domain.App, error) {
	if s.Admission != nil {
		release, err := s.Admission.AcquireMetadata(ctx)
		if err != nil {
			return domain.App{}, err
		}
		defer release()
	}
	// One autocommit SELECT is a consistent snapshot. Never reuse the
	// returned row for a subsequent authorization decision.
	row, err := s.routeReader.Query().Where(app.AppKeyEQ(key)).Only(ctx)
	if err != nil {
		return domain.App{}, classify(err)
	}
	return appDomain(row)
}

type tx struct {
	entityClient func() *ent.Client
	org          string
	store        *Store
	sql          *sql.Tx
	ctx          context.Context
	app          string
	write        bool
}

func (t *tx) exec(q string, args ...any) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.sql.ExecContext(t.ctx, q, args...)
	return classify(e, "execute")
}
func (t *tx) execCount(q string, args ...any) (int64, error) {
	if !t.write {
		return 0, domain.ErrForbidden
	}
	result, err := t.sql.ExecContext(t.ctx, q, args...)
	if err != nil {
		return 0, classify(err, "execute")
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, classify(err, "execute")
	}
	return n, nil
}

func (t *tx) one(q string, args ...any) *sql.Row {
	return t.sql.QueryRowContext(t.ctx, q, args...)
}
func (t *tx) rows(q string, args ...any) (*sql.Rows, error) {
	r, e := t.sql.QueryContext(t.ctx, q, args...)
	return r, classify(e, "query")
}
func (t *tx) lock(enabled bool) string {
	if enabled && t.write {
		return " FOR UPDATE"
	}
	return ""
}
func (t *tx) seal(kind string, value any) ([]byte, error) {
	data, err := encodePayload(kind, value)
	if err != nil {
		return nil, diagnostic.Wrap(errors.Join(domain.ErrUnavailable, err), "storage", "encode")
	}
	return t.store.vault.Seal(t.app+":"+kind, data)
}
func (t *tx) open(kind string, b []byte, v any) error {
	data, err := t.store.vault.Open(t.app+":"+kind, b)
	if err != nil {
		return diagnostic.Wrap(errors.Join(domain.ErrUnavailable, err), "storage", "decode")
	}
	if err = decodePayload(kind, data, v); err != nil {
		return diagnostic.Wrap(errors.Join(domain.ErrUnavailable, err), "storage", "decode")
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// CheckWriter is the cheap runtime gate. Startup additionally verifies
// the full migration history and runtime grants in CheckRuntime.
func (s *Store) CheckWriter(ctx context.Context) error {
	// Use a single connection and snapshot for both the schema and server role.
	// Do not write a sentinel or require replication administration privileges.
	const q = `SELECT version,dirty,@@GLOBAL.read_only,
		@@GLOBAL.super_read_only,@@SESSION.transaction_read_only
		FROM authova_schema WHERE singleton=1`
	var version, dirty int
	var replica, fenced, readOnly bool
	if e := s.db.QueryRowContext(ctx, q).Scan(&version, &dirty, &replica, &fenced, &readOnly); e != nil {
		return e
	}
	if version != schemaVersion || dirty != 0 {
		return fmt.Errorf("database schema requires a clean version %d migration", schemaVersion)
	}
	if replica || fenced || readOnly {
		return errReadOnlyWriter
	}
	return nil
}

var errReadOnlyWriter = errors.New("MySQL runtime requires a writable primary")

func (s *Store) ConnectionLimit(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT @@GLOBAL.max_connections").Scan(&n)
	return n, err
}
