package schemaplan

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"entgo.io/ent/schema/field"
	entmodel "github.com/carvebloom/authova/internal/ent/migrate"
)

// Inspect the inputs before a DB exists. TestAtlasPlanning separately verifies
// that the final physical schema actually implements this model.
func TestMySQLConventions(t *testing.T) {
	raw, err := models.ReadFile("model/mysql.json")
	if err != nil {
		t.Fatal(err)
	}
	specs := map[string]tableSpec{}
	if err = json.Unmarshal(raw, &specs); err != nil {
		t.Fatal(err)
	}
	generic := regexp.MustCompile(`^(app_id|operator_id|email_digest|slug|app_key)(_[0-9]+)?$`)
	identifier := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	foreignKeys := make(map[string]string)
	for table, spec := range specs {
		if !identifier.MatchString(table) || len(spec.PrimaryKey) == 0 {
			t.Errorf("missing identity or invalid table name: %s", table)
		}
		for _, fk := range spec.ForeignKeys {
			if owner, exists := foreignKeys[fk.Name]; exists {
				t.Errorf("duplicate foreign key %s on %s and %s", fk.Name, table, owner)
			}
			foreignKeys[fk.Name] = table
			if !identifier.MatchString(fk.Name) || strings.Contains(fk.Name, "_ibfk_") {
				t.Errorf("unnamed relationship: %s.%s", table, fk.Name)
			}
		}
		indexes := make(map[string]bool)
		for _, i := range spec.Indexes {
			if indexes[i.Name] {
				t.Errorf("duplicate index: %s.%s", table, i.Name)
			}
			indexes[i.Name] = true
			if !identifier.MatchString(i.Name) || generic.MatchString(i.Name) {
				t.Errorf("ambiguous index: %s.%s", table, i.Name)
			}
		}
		for name, c := range spec.Columns {
			if !identifier.MatchString(name) {
				t.Errorf("invalid column: %s.%s", table, name)
			}
			if name == "payload" && (c.Null || c.Type != "longblob") {
				t.Errorf("SQL payload type drift: %s.%s", table, name)
			}
			// Rules are looked up by principal; expiry is checked on read.
			if name == "expires_at" && table != "operation_rules" {
				requireExpiryIndex(t, table, spec.Indexes)
			}
			if timestamp(name) && c.Type != "bigint" {
				t.Errorf("timestamp must use bigint: %s.%s", table, name)
			}
		}
	}
	for _, table := range entmodel.Tables {
		spec, ok := specs[table.Name]
		if !ok {
			t.Errorf("missing physical mapping: %s", table.Name)
			continue
		}
		for _, c := range table.Columns {
			if !identifier.MatchString(c.Name) {
				t.Errorf("invalid column: %s.%s", table.Name, c.Name)
			}
			if timestamp(c.Name) && c.Type != field.TypeInt64 {
				t.Errorf("timestamp must use int64: %s.%s", table.Name, c.Name)
			}
			switch c.Name {
			case "revoked", "require_mfa", "used", "current_key", "outcome_unknown", "mfa", "risk", "appeal":
				if c.Type != field.TypeInt8 || c.Nullable || spec.Checks["ck_"+table.Name+"_"+c.Name] != c.Name+" IN (0,1)" {
					t.Errorf("expected non-null 0/1 flag: %s.%s", table.Name, c.Name)
				}
			case "status":
				checked := false
				for _, expr := range spec.Checks {
					if strings.Contains(strings.ReplaceAll(strings.ToLower(expr), "`", ""), "status in (") {
						checked = true
					}
				}
				if !checked {
					t.Errorf("status lacks a check: %s", table.Name)
				}
			case "payload":
				if c.Nullable || c.Type != field.TypeBytes {
					t.Errorf("sealed payload type drift: %s", table.Name)
				}
			case "expires_at":
				indexes := make([]indexSpec, len(table.Indexes))
				for i, idx := range table.Indexes {
					for _, col := range idx.Columns {
						indexes[i].Columns = append(indexes[i].Columns, col.Name)
					}
				}
				requireExpiryIndex(t, table.Name, indexes)
			}
		}
	}
}

func requireExpiryIndex(t *testing.T, table string, indexes []indexSpec) {
	t.Helper()
	prefix := []string{"app_id", "expires_at"}
	if table == "management_sessions" || table == "platform_idempotency" {
		prefix = prefix[1:]
	}
	for _, idx := range indexes {
		if len(idx.Columns) >= len(prefix) && slices.Equal(idx.Columns[:len(prefix)], prefix) {
			return
		}
	}
	t.Errorf("expiry index on %s must begin with %v", table, prefix)
}

func timestamp(column string) bool {
	return strings.HasSuffix(column, "_at") || strings.HasSuffix(column, "_at_us") || strings.HasSuffix(column, "_until")
}
