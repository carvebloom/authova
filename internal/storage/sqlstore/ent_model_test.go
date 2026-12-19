package sqlstore

import (
	"context"
	"database/sql"
	"os"
	"reflect"
	"strings"
	"testing"

	"ariga.io/atlas/sql/mysql"

	"ariga.io/atlas/sql/schema"
	entmodel "github.com/carvebloom/authova/internal/ent/migrate"
)

// Ent's entity ID is an adapter-local convenience. Physical compound identity
// remains defined by reviewed versioned DDL. This gate compares all mapped
// columns and the actual Atlas-inspected PK/FK/index graph, using runtime users.
// It never calls Schema.Create or produces an executable Ent-only diff.
func TestEntPhysicalMapping(t *testing.T) {
	keys := map[string][]string{
		"organizations": {"id"}, "organization_members": {"app_id", "id"}, "organization_client_admissions": {"app_id", "id"}, "organization_tokens": {"app_id", "token_id"},
		"apps": {"id"}, "operators": {"id"}, "management_sessions": {"digest"}, "outbox": {"id"},
		"clients": {"app_id", "id"}, "users": {"app_id", "id"}, "sessions": {"app_id", "id"}, "flows": {"app_id", "id"},
		"codes": {"app_id", "digest"}, "refresh_tokens": {"app_id", "digest"}, "refresh_families": {"app_id", "id"}, "access_tokens": {"app_id", "id"},
		"challenges": {"app_id", "id"}, "connections": {"app_id", "id"}, "signing_keys": {"app_id", "id"}, "audit_events": {"app_id", "id"},
		"identifiers": {"app_id", "kind", "digest"}, "admin_grants": {"app_id", "user_id"}, "oauth_consents": {"app_id", "user_id", "client_id"},
		"external_identities": {"app_id", "connection_id", "subject_digest"}, "idempotency": {"app_id", "idem_key"}, "platform_idempotency": {"operator_id", "idem_key"},
		"agents": {"app_id", "id"}, "agent_installations": {"app_id", "id"}, "agent_grants": {"app_id", "id"}, "agent_tokens": {"app_id", "token_id"},
		"passkeys": {"app_id", "id"}, "passkey_ceremonies": {"app_id", "id"},
	}
	fkCounts := map[string]int{"organizations": 1, "organization_members": 2, "organization_client_admissions": 2, "organization_tokens": 3, "clients": 1, "users": 1, "sessions": 1, "flows": 1, "codes": 1, "refresh_tokens": 1, "refresh_families": 2, "access_tokens": 4, "challenges": 1, "connections": 1, "signing_keys": 1, "identifiers": 1, "admin_grants": 1, "oauth_consents": 2, "external_identities": 2, "idempotency": 1, "platform_idempotency": 1, "management_sessions": 1, "outbox": 1, "agents": 1, "agent_installations": 2, "agent_grants": 3, "agent_tokens": 4, "passkeys": 1, "passkey_ceremonies": 1}
	uniques := map[string][]string{"clients": {"app_id", "client_id"}, "sessions": {"app_id", "handle_digest"}, "refresh_tokens": {"app_id", "family_id", "generation"}, "agents": {"app_id", "client_id"}, "passkeys": {"app_id", "credential_hash"}}
	for _, dialect := range []string{"mysql"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := os.Getenv("AUTHOVA_TEST_" + strings.ToUpper(dialect) + "_DSN")
			if dsn == "" {
				t.Skip("explicit runtime database fixture required")
			}
			ctx := context.Background()
			driver := "mysql"

			db, err := sql.Open(driver, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			var name string
			inspector, err := mysql.Open(tx)
			if err == nil {
				err = tx.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&name)
			}
			if err != nil {
				t.Fatal(err)
			}
			physical, err := inspector.InspectSchema(ctx, name, &schema.InspectOptions{Mode: schema.InspectTables})
			if err != nil {
				t.Fatal(err)
			}
			if len(keys) != len(entmodel.Tables) {
				t.Fatal("mapped table identity inventory is incomplete")
			}
			for _, entity := range entmodel.Tables {
				table, ok := physical.Table(entity.Name)
				if !ok {
					t.Fatal("mapped table missing", entity.Name)
				}
				if table.PrimaryKey == nil || !reflect.DeepEqual(indexColumns(table.PrimaryKey), keys[entity.Name]) {
					t.Fatal("physical primary key changed", entity.Name)
				}
				if len(table.ForeignKeys) != fkCounts[entity.Name] {
					t.Fatal("physical foreign-key graph changed", entity.Name, len(table.ForeignKeys))
				}
				allowedExtra := 0
				if entity.Name == "signing_keys" {
					allowedExtra = 1
				}
				if len(table.Columns) != len(entity.Columns)+allowedExtra {
					t.Fatal("mapped column inventory changed", entity.Name)
				}
				for _, field := range entity.Columns {
					column, ok := table.Column(field.Name)
					if !ok || field.Nullable != column.Type.Null {
						t.Fatal("mapped column/nullability drift", entity.Name, field.Name)
					}
					if text, ok := column.Type.Type.(*schema.StringType); ok && field.Size > 0 && int64(text.Size) != field.Size {
						t.Fatal("mapped string length drift", entity.Name, field.Name, text.Size, field.Size)
					}
				}
				for _, fk := range table.ForeignKeys {
					_, localApp := table.Column("app_id")
					_, remoteApp := fk.RefTable.Column("app_id")
					if localApp && remoteApp {
						bound := false
						for i, c := range fk.Columns {
							if c.Name == "app_id" && fk.RefColumns[i].Name == "app_id" {
								bound = true
							}
						}
						if !bound {
							t.Fatal("foreign key permits cross-App reference", table.Name, fk.Symbol)
						}
					}
				}
				if cols, ok := uniques[entity.Name]; ok {
					found := false
					for _, index := range table.Indexes {
						if index.Unique && reflect.DeepEqual(indexColumns(index), cols) {
							found = true
						}
					}
					if !found {
						t.Fatal("physical compound uniqueness missing", table.Name, cols)
					}
				}
			}
			keysTable, _ := physical.Table("signing_keys")
			current, ok := keysTable.Index("signing_keys_current_unique")
			if !ok || !current.Unique {
				t.Fatal("current signing-key uniqueness missing")
			}
			{
				column, ok := keysTable.Column("current_app_id")
				if !ok || !reflect.DeepEqual(indexColumns(current), []string{"current_app_id"}) {
					t.Fatal("current signing-key generated index missing")
				}
				generated := false
				for _, attr := range column.Attrs {
					if expr, ok := attr.(*schema.GeneratedExpr); ok && strings.Contains(expr.Expr, "current_key") && strings.Contains(expr.Expr, "app_id") {
						generated = true
					}
				}
				if !generated {
					t.Fatal("current signing-key generated expression missing")
				}
			}
			checkSQLTables(t, physical, keys)
			t.Logf("Atlas inspected %d Ent mappings and %d physical tables under the runtime role", len(keys), len(physical.Tables))
		})
	}
}
func indexColumns(index *schema.Index) []string {
	cols := make([]string, len(index.Parts))
	for i, part := range index.Parts {
		if part.C != nil {
			cols[i] = part.C.Name
		}
	}
	return cols
}

// Keep SQL-only tables visible alongside generated mappings. Adding a table
// requires a reviewed owner, key and lifecycle, not just an Ent exception.
func checkSQLTables(t *testing.T, physical *schema.Schema, mapped map[string][]string) {
	t.Helper()
	keys := map[string][]string{
		"authova_schema": {"singleton"}, "authova_migration_history": {"version"}, "authova_atlas_revisions": {"version"},
		"owner_locks": {"app_id"}, "outbox_dispatch": {"app_id"},
		"ops_accounts": {"app_id", "user_id"}, "ops_events": {"app_id", "user_id", "created_at", "event_id"},
		"ops_counts": {"app_id", "bucket", "shard", "metric"}, "ops_activity": {"app_id", "bucket", "user_id"},
		"audit_search": {"app_id", "event_id"}, "operation_work": {"app_id", "id"}, "operation_rules": {"app_id", "principal"},
	}
	for _, table := range physical.Tables {
		if _, ok := mapped[table.Name]; ok {
			continue
		}
		if _, ok := keys[table.Name]; !ok {
			t.Errorf("unregistered table %s", table.Name)
		}
	}
	for name, pk := range keys {
		table, ok := physical.Table(name)
		if !ok || table.PrimaryKey == nil || !reflect.DeepEqual(indexColumns(table.PrimaryKey), pk) {
			t.Fatalf("SQL table or primary key drift: %s", name)
		}
		if _, duplicate := mapped[name]; duplicate {
			t.Fatal("duplicate table ownership", name)
		}
	}
	for _, link := range []struct{ child, parent, key string }{
		{"ops_accounts", "users", "user_id"}, {"ops_events", "audit_events", "event_id"}, {"audit_search", "audit_events", "event_id"},
	} {
		table, _ := physical.Table(link.child)
		if len(table.ForeignKeys) != 1 {
			t.Fatal("expected one lifecycle constraint", link.child)
		}
		fk := table.ForeignKeys[0]
		if fk.RefTable.Name != link.parent || fk.OnDelete != schema.Cascade || len(fk.Columns) != 2 || len(fk.RefColumns) != 2 ||
			fk.Columns[0].Name != "app_id" || fk.RefColumns[0].Name != "app_id" || fk.Columns[1].Name != link.key || fk.RefColumns[1].Name != "id" {
			t.Fatal("projection must cascade with its own App-scoped record", link.child)
		}
	}
	for _, item := range []struct{ table, name, columns string }{
		{"ops_events", "ops_event_fk_idx", "app_id,event_id"},
		{"ops_events", "ops_event_kind_idx", "app_id,user_id,kind,created_at,event_id"},
		{"ops_accounts", "ops_accounts_expiry_idx", "app_id,status,ban_until,user_id"},
		{"ops_accounts", "ops_accounts_created_idx", "app_id,created_at,user_id"},
		{"ops_accounts", "ops_accounts_status_idx", "app_id,status,created_at,user_id"},
		{"ops_accounts", "ops_accounts_risk_idx", "app_id,risk,created_at,user_id"},
		{"ops_accounts", "ops_accounts_appeal_idx", "app_id,appeal,created_at,user_id"},
		{"ops_accounts", "ops_accounts_mfa_idx", "app_id,mfa,created_at,user_id"},
		{"audit_search", "audit_search_actor_idx", "app_id,actor_key,created_at,event_id"},
		{"audit_search", "audit_search_subject_idx", "app_id,subject_key,created_at,event_id"},
		{"audit_search", "audit_search_action_idx", "app_id,action_key,created_at,event_id"},
		{"operation_work", "work_turn_idx", "app_id,state,served_at,id"},
		{"outbox_dispatch", "outbox_dispatch_due", "next_dispatch_at,app_id"},
	} {
		table, _ := physical.Table(item.table)
		index, ok := table.Index(item.name)
		if !ok || strings.Join(indexColumns(index), ",") != item.columns {
			t.Fatal("lookup index drift", item.name)
		}
	}
}
