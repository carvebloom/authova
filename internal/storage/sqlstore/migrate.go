package sqlstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	dbdriver "database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/carvebloom/authova/internal/diagnostic"
	migrationcatalog "github.com/carvebloom/authova/internal/migrations"
	"time"
)

var schemaVersion = migrationcatalog.LatestVersion()

// Migrate uses a dedicated deployment credential. Runtime startup never migrates.
func (s *Store) Migrate(ctx context.Context) error {
	return s.migrate(ctx, 0, schemaVersion)
}

// MigrateFrom accepts one exact transition from a previously migrated database.
// It checks the starting state and history under the migration lock.
func (s *Store) MigrateFrom(ctx context.Context, from, to int) error {
	if from < 1 || to != schemaVersion || to-1 != from {
		return errors.New("guarded migration target must be the next compiled schema version")
	}
	return s.migrate(ctx, from, to)
}

func (s *Store) migrate(ctx context.Context, expectedFrom, target int) (result error) {
	if target < 1 || target > schemaVersion || expectedFrom != 0 && expectedFrom+1 != target {
		return errors.New("invalid migration range")
	}
	if err := migrationcatalog.Validate(s.dialect); err != nil {
		return err
	}
	c, e := s.db.Conn(ctx)
	if e != nil {
		return e
	}
	defer c.Close()
	{
		var ok int
		if e = c.QueryRowContext(ctx, "SELECT GET_LOCK('authova_migrate',10)").Scan(&ok); e != nil || ok != 1 {
			return errors.New("cannot acquire migration lock")
		}
		defer func() {
			if e := releaseMigrationLock(c, "SELECT RELEASE_LOCK('authova_migrate')"); e != nil {
				result = diagnostic.Combine(result, e, result == nil)
				diagnostic.Log(ctx, "storage", "cleanup", result)
			}
		}()
	}
	if e = s.checkMigrationNamespace(ctx, c); e != nil {
		return e
	}
	version, checksum, e := migrationSource(ctx, c, expectedFrom)
	if e != nil {
		return e
	}
	// The fold retires legacy tables. A plain bootstrap or restart must
	// never trigger a destructive upgrade of a versioned database.
	if expectedFrom == 0 && version > 0 && version < schemaVersion {
		return errors.New("existing schema requires a guarded migration with exact source and target versions")
	}
	names, e := migrationcatalog.Names(s.dialect)
	if e != nil {
		return e
	}
	if expectedFrom != 0 {
		if e = s.verifyUpgrade(ctx, c, names, version, checksum, expectedFrom, target); e != nil {
			return e
		}
	}
	executor, e := migrationcatalog.NewExecutor(ctx, c, s.dialect)
	if e != nil {
		return e
	}
	for index, name := range names[:target] {
		next := index + 1
		if expectedFrom != 0 && next <= version {
			if e = executor.Baseline(ctx, name); e != nil {
				return e
			}
			continue
		}
		data, e := migrations.ReadFile("sql/" + s.dialect + "/" + name)
		if e != nil {
			return e
		}
		hash := sha256.Sum256(data)
		want := hex.EncodeToString(hash[:])
		if next <= version {
			if e = verifyBaseline(ctx, c, next, version, checksum, want); e != nil {
				return e
			}
			if e = executor.Baseline(ctx, name); e != nil {
				return e
			}
			continue
		}
		if name == "006_fold_indexes.sql" {
			if e = verifyFoldSource(ctx, c); e != nil {
				return e
			}
		}
		if _, e = c.ExecContext(ctx, "UPDATE authova_schema SET dirty=1 WHERE singleton=1"); e != nil {
			return e
		}
		if e = executor.Apply(ctx, name); e != nil {
			return fmt.Errorf("migration %d failed (dirty marker retained): %w", next, e)
		}
		if name == "008_realm_directory.sql" || name == "003_operations.sql" || name == "004_governance.sql" || name == "005_work_queue.sql" {
			if e = s.backfillOperations(ctx, c, name); e != nil {
				return fmt.Errorf("operations projection failed (dirty marker retained): %w", e)
			}
		}
		if _, e = c.ExecContext(ctx, "INSERT INTO authova_migration_history(version,checksum) VALUES (?,?)", next, want); e != nil {
			return e
		}
		if _, e = c.ExecContext(ctx, "UPDATE authova_schema SET version=?,dirty=0,checksum=? WHERE singleton=1", next, want); e != nil {
			return e
		}
		version = next
	}
	return nil
}

func verifyBaseline(ctx context.Context, c *sql.Conn, next, version int, checksum, want string) error {
	var stored string
	err := c.QueryRowContext(ctx, "SELECT checksum FROM authova_migration_history WHERE version=?", next).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) && next == version {
		stored = checksum
		if _, e := c.ExecContext(ctx, "INSERT INTO authova_migration_history(version,checksum) VALUES (?,?)", next, stored); e != nil {
			return e
		}
	} else if err != nil {
		return err
	}
	if stored != want {
		return errors.New("migration checksum mismatch")
	}
	return nil
}

func (s *Store) verifyUpgrade(ctx context.Context, c *sql.Conn, names []string, version int, checksum string, expectedFrom, target int) error {
	if version != expectedFrom {
		return errors.New("guarded migration source version mismatch")
	}
	if err := s.checkMigrationHistory(ctx, c, names[:version], checksum); err != nil {
		return err
	}
	if expectedFrom == 7 && target == 8 {
		return s.verifyDirectorySource(ctx, c)
	}
	if expectedFrom == 6 && target == 7 {
		return verifyV7Source(ctx, c)
	}
	return nil
}

func (s *Store) checkMigrationHistory(ctx context.Context, c *sql.Conn, names []string, latestChecksum string) error {
	var count int
	if err := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM authova_migration_history").Scan(&count); err != nil {
		return err
	}
	if count != len(names) {
		return errors.New("guarded migration source history count mismatch")
	}
	for index, name := range names {
		data, err := migrations.ReadFile("sql/" + s.dialect + "/" + name)
		if err != nil {
			return err
		}
		var stored string
		if err = c.QueryRowContext(ctx, "SELECT checksum FROM authova_migration_history WHERE version=?", index+1).Scan(&stored); err != nil {
			return err
		}
		expected := sha256.Sum256(data)
		if stored != hex.EncodeToString(expected[:]) || (index == len(names)-1 && latestChecksum != stored) {
			return errors.New("guarded migration source checksum mismatch")
		}
	}
	return nil
}

func releaseMigrationLock(conn *sql.Conn, statement string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, e := conn.ExecContext(ctx, statement); e != nil {
		// sql.Conn.Close returns a healthy connection to the pool; force physical
		// disposal on unlock failure so an advisory lock cannot survive reuse.
		_ = conn.Raw(func(any) error { return dbdriver.ErrBadConn })
		return diagnostic.Wrap(e, "storage", "cleanup")
	}
	return nil
}

// The unpublished baseline is only initialized in an empty application schema.
// Existing migration histories must match their compiled checksums; no renumbering.
func (s *Store) checkMigrationNamespace(ctx context.Context, c *sql.Conn) error {
	condition := "table_schema=DATABASE()"

	var existing, total int
	if e := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE "+condition+" AND table_name='authova_schema'").Scan(&existing); e != nil {
		return e
	}
	if existing > 0 {
		return nil
	}
	if e := c.QueryRowContext(ctx, "SELECT COUNT(*) FROM information_schema.tables WHERE "+condition).Scan(&total); e != nil {
		return e
	}
	if total > 0 {
		return errors.New("initial migration requires an empty database schema; refusing to adopt unversioned tables")
	}
	return nil
}

// The caller holds the migration lock on this same connection. Only the
// unguarded bootstrap path may initialize bookkeeping tables.
func migrationSource(ctx context.Context, c *sql.Conn, expectedFrom int) (version int, checksum string, e error) {
	if expectedFrom == 0 {
		if _, e = c.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS authova_schema (singleton INTEGER PRIMARY KEY, version INTEGER NOT NULL, dirty INTEGER NOT NULL, checksum VARCHAR(64) NOT NULL)"); e != nil {
			return 0, "", e
		}
		if _, e = c.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS authova_migration_history (version INTEGER PRIMARY KEY, checksum VARCHAR(64) NOT NULL)"); e != nil {
			return 0, "", e
		}
	}
	var dirty int
	e = c.QueryRowContext(ctx, "SELECT version,dirty,checksum FROM authova_schema WHERE singleton=1").Scan(&version, &dirty, &checksum)
	if e != nil {
		if expectedFrom != 0 || !errors.Is(e, sql.ErrNoRows) {
			return 0, "", e
		}
		if _, e = c.ExecContext(ctx, "INSERT INTO authova_schema VALUES (1,0,0,'')"); e != nil {
			return 0, "", e
		}
		version = 0
	}
	if dirty != 0 {
		return 0, "", errors.New("dirty migration: reconcile or restore before retry")
	}
	if version > schemaVersion {
		return 0, "", fmt.Errorf("database schema version %d is newer than this binary (%d); use a matching binary or a new empty database", version, schemaVersion)
	}
	return version, checksum, nil
}
