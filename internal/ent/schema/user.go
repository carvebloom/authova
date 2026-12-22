package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// User retains the compound physical identity (app_id,id). All adapter queries
// must bind both components; Ent's single-ID convenience APIs are not exposed.
type User struct{ ent.Schema }

func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.String("app_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.String("status").MaxLen(16).SchemaType(map[string]string{"mysql": "varchar(16)"}),
		field.Int64("session_epoch").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Int64("created_at").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Bytes("payload").SchemaType(map[string]string{"mysql": "longblob"}),
		field.Bytes("directory_payload").Optional().SchemaType(map[string]string{"mysql": "blob"}),
		field.Int8("mfa").SchemaType(map[string]string{"mysql": "tinyint"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "0"})),
		field.Int8("risk").SchemaType(map[string]string{"mysql": "tinyint"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "0"})),
		field.Int8("appeal").SchemaType(map[string]string{"mysql": "tinyint"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "0"})),
		field.Int64("ban_until").SchemaType(map[string]string{"mysql": "bigint"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "0"})),
		field.Int64("last_login").SchemaType(map[string]string{"mysql": "bigint"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "0"})),
	}
}

func (User) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("app_id", "status", "id").StorageKey("users_status_id_idx"),
		index.Fields("app_id", "created_at", "id").StorageKey("users_created_idx"),
		index.Fields("app_id", "status", "created_at", "id").StorageKey("users_status_idx"),
		index.Fields("app_id", "risk", "created_at", "id").StorageKey("users_risk_idx"),
		index.Fields("app_id", "mfa", "created_at", "id").StorageKey("users_mfa_idx"),
		index.Fields("app_id", "appeal", "created_at", "id").StorageKey("users_appeal_idx"),
		index.Fields("app_id", "status", "ban_until", "id").StorageKey("users_expiry_idx"),
	}
}
