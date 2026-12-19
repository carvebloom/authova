package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type RefreshFamily struct{ ent.Schema }

func (RefreshFamily) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.String("app_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.String("client_id").MaxLen(64).SchemaType(map[string]string{"mysql": "varchar(64)"}),
		field.String("session_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.Int64("expires_at").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Int8("revoked").SchemaType(map[string]string{"mysql": "tinyint"})}
}
func (RefreshFamily) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "refresh_families"}}
}

func (RefreshFamily) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id", "expires_at").StorageKey("idx_refresh_families_expiry")}
}
