package schemaplan

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"ariga.io/atlas/sql/schema"
)

// Protection snapshots objects the OSS table differ must not own. Only hashes
// leave the DB, not function bodies or potential credentials in definitions.
type Protection struct {
	Kind   string `json:"kind"`
	Count  int    `json:"count"`
	SHA256 string `json:"sha256"`
}

func InspectProtection(ctx context.Context, tx *sql.Tx, dialect, name string) ([]Protection, error) {
	type query struct{ kind, sql string }
	var queries []query

	if dialect == "mysql" {
		if err := mysqlVisibility(ctx, tx, name); err != nil {
			return nil, err
		}
		queries = []query{
			{"triggers", `SELECT JSON_ARRAY(TRIGGER_NAME,EVENT_MANIPULATION,EVENT_OBJECT_TABLE,ACTION_STATEMENT,ACTION_TIMING,DEFINER) FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA=?`},
			{"routines", `SELECT IF(ROUTINE_DEFINITION IS NULL,NULL,JSON_ARRAY(ROUTINE_NAME,ROUTINE_TYPE,ROUTINE_DEFINITION,SECURITY_TYPE,DEFINER)) FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA=?`},
			{"views", `SELECT IF(VIEW_DEFINITION IS NULL,NULL,JSON_ARRAY(TABLE_NAME,VIEW_DEFINITION,CHECK_OPTION,SECURITY_TYPE,DEFINER)) FROM information_schema.VIEWS WHERE TABLE_SCHEMA=?`},
		}
	} else {
		return nil, fmt.Errorf("unsupported dialect")
	}
	out := []Protection{}
	for _, q := range queries {
		rows, err := tx.QueryContext(ctx, q.sql, name)
		if err != nil {
			return nil, err
		}
		values := []string{}
		for rows.Next() {
			var v sql.NullString
			if err = rows.Scan(&v); err != nil {
				rows.Close()
				return nil, err
			}
			if !v.Valid {
				rows.Close()
				return nil, fmt.Errorf("cannot inspect protected %s definitions", q.kind)
			}
			values = append(values, v.String)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		sort.Strings(values)
		hash := sha256.Sum256([]byte(strings.Join(values, "\n")))
		out = append(out, Protection{q.kind, len(values), hex.EncodeToString(hash[:])})
	}
	return out, nil
}

func ValidateBoundForeignKeys(s *schema.Schema) error {
	for _, t := range s.Tables {
		for _, fk := range t.ForeignKeys {
			_, local := t.Column("app_id")
			_, remote := fk.RefTable.Column("app_id")
			if local && remote {
				bound := false
				for i, c := range fk.Columns {
					if c.Name == "app_id" && fk.RefColumns[i].Name == "app_id" {
						bound = true
					}
				}
				if !bound {
					return fmt.Errorf("foreign key %s on %s is not App-bound", fk.Symbol, t.Name)
				}
			}
		}
	}
	return nil
}

// MySQL filters information_schema by privilege. Absence is only meaningful
// when the planning account can see all routines, views and triggers in scope.
func mysqlVisibility(ctx context.Context, tx *sql.Tx, name string) error {
	rows, err := tx.QueryContext(ctx, "SHOW GRANTS FOR CURRENT_USER")
	if err != nil {
		return err
	}
	defer rows.Close()
	routine, view, trigger := false, false, false
	scope := " ON `" + strings.ReplaceAll(strings.ToUpper(name), "`", "``") + "`.* "
	for rows.Next() {
		var grant string
		if err = rows.Scan(&grant); err != nil {
			return err
		}
		g := strings.ToUpper(grant)
		global := strings.Contains(g, " ON *.* ")
		local := strings.Contains(g, scope)
		all := strings.Contains(g, "ALL PRIVILEGES")
		if global && (all || strings.Contains(g, "SHOW_ROUTINE")) {
			routine = true
		}
		if (global || local) && (all || strings.Contains(g, "SHOW VIEW")) {
			view = true
		}
		if (global || local) && (all || strings.Contains(g, "TRIGGER")) {
			trigger = true
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if !routine || !view || !trigger {
		return fmt.Errorf("complete MySQL protection inspection requires SHOW_ROUTINE globally and SHOW VIEW/TRIGGER in this schema (direct grants or owner); table-only planning remains available to restricted runtime users")
	}
	return nil
}
