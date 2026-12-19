package sqlstore

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

var errMigrationWriteSeen = errors.New("first migration write reached")

type migrationAdmissionFixture struct {
	driver.Conn
	reads  int
	writes int
	lock   bool
	want   []migrationRead
}

type migrationRead struct {
	prefix string
	values []driver.Value
}

func (f *migrationAdmissionFixture) Open(string) (driver.Conn, error) { return f, nil }
func (f *migrationAdmissionFixture) Close() error                     { return nil }

func (f *migrationAdmissionFixture) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if f.reads == len(f.want) || !strings.HasPrefix(query, f.want[f.reads].prefix) || (!f.lock && f.reads != 0) {
		return nil, fmt.Errorf("unexpected migration query: %s", query)
	}
	f.lock = true
	row := f.want[f.reads].values
	f.reads++
	return &migrationAdmissionRows{row: row}, nil
}

func (f *migrationAdmissionFixture) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if query == "SELECT RELEASE_LOCK('authova_migrate')" {
		f.lock = false
		return driver.RowsAffected(0), nil
	}
	f.writes++
	return nil, errMigrationWriteSeen
}

type migrationAdmissionRows struct{ row []driver.Value }

func (r *migrationAdmissionRows) Columns() []string { return make([]string, len(r.row)) }
func (r *migrationAdmissionRows) Close() error      { return nil }
func (r *migrationAdmissionRows) Next(dest []driver.Value) error {
	if r.row == nil {
		return io.EOF
	}
	copy(dest, r.row)
	r.row = nil
	return nil
}

func TestGuardedMigrationApprovesOnlyExactSourceBeforeWrites(t *testing.T) {
	const checksum = "a1db734a974638780c9aa29140e406d525d23e6388dd79cac191b11321ce38f5"
	const fourth = "513246aab85713831a338b24791c818eef65ae23b6977c1b59fadc6934eb4220"
	const third = "e921cb53e87ff6afd71a8fcc2e664d7c24349f0bdfc299b846703cca20087050"
	const previous = "92fffe90e6cbcfe93dd11b93beaa2d4c60289e25f9270318d1c38917dc0348c3"
	const second = "3c0298657565ba7109fbc3b09d6731dacc2186dc53ba2a77d785990dcd0ea6dd"
	for _, tc := range []struct {
		name      string
		target    int
		source    int64
		dirty     int64
		current   string
		count     int64
		history   string
		wantErr   string
		wantWrite bool
	}{
		{name: "exact", target: 6, source: 5, current: checksum, count: 5, history: checksum, wantWrite: true},
		{name: "wrong compiled target", target: 7, wantErr: "target must be"},
		{name: "already applied", target: 6, source: 6, wantErr: "source version mismatch"},
		{name: "dirty", target: 6, source: 5, dirty: 1, wantErr: "dirty migration"},
		{name: "incomplete history", target: 6, source: 5, current: checksum, wantErr: "history count mismatch"},
		{name: "history tampered", target: 6, source: 5, current: checksum, count: 5, history: "other", wantErr: "checksum mismatch"},
		{name: "wrong current checksum", target: 6, source: 5, current: "other", count: 5, history: checksum, wantErr: "checksum mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &migrationAdmissionFixture{}
			if tc.target == 6 {
				f.want = []migrationRead{
					{"SELECT GET_LOCK(", []driver.Value{int64(1)}},
					{"SELECT COUNT(*) FROM information_schema.tables", []driver.Value{int64(1)}},
					{"SELECT version,dirty,checksum FROM authova_schema", []driver.Value{tc.source, tc.dirty, tc.current}},
				}
				if tc.source == 5 && tc.dirty == 0 {
					f.want = append(f.want, migrationRead{"SELECT COUNT(*) FROM authova_migration_history", []driver.Value{tc.count}})
					if tc.count == 5 {
						f.want = append(f.want, migrationRead{"SELECT checksum FROM authova_migration_history WHERE version=?", []driver.Value{previous}})
						f.want = append(f.want, migrationRead{"SELECT checksum FROM authova_migration_history WHERE version=?", []driver.Value{second}})
						f.want = append(f.want, migrationRead{"SELECT checksum FROM authova_migration_history WHERE version=?", []driver.Value{third}})
						f.want = append(f.want, migrationRead{"SELECT checksum FROM authova_migration_history WHERE version=?", []driver.Value{fourth}})
						f.want = append(f.want, migrationRead{"SELECT checksum FROM authova_migration_history WHERE version=?", []driver.Value{tc.history}})
					}
				}
			}
			name := fmt.Sprintf("authova_guarded_migration_%d", unlockSequence.Add(1))
			sql.Register(name, f)
			db, err := sql.Open(name, "")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			err = (&Store{db: db, dialect: "mysql"}).MigrateFrom(context.Background(), 5, tc.target)
			if f.lock || f.reads != len(f.want) {
				t.Fatalf("query count or lock state wrong: read %d of %d, locked %t", f.reads, len(f.want), f.lock)
			}
			if tc.wantWrite {
				if !errors.Is(err, errMigrationWriteSeen) || f.writes != 1 {
					t.Fatalf("exact source did not reach migration executor: %v, writes %d", err, f.writes)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || f.writes != 0 {
				t.Fatalf("unexpected refusal: %v, writes %d", err, f.writes)
			}
		})
	}
}
