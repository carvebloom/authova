package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type ManagementSession struct{ ent.Schema }

func (ManagementSession) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(64).StorageKey("digest").SchemaType(map[string]string{"mysql": "varchar(64)"}),
		field.String("operator_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.Int64("expires_at").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Int8("revoked").SchemaType(map[string]string{"mysql": "tinyint"}),
		field.Bytes("payload").SchemaType(map[string]string{"mysql": "longblob"})}
}
func (ManagementSession) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "management_sessions"}}
}

func (ManagementSession) Indexes() []ent.Index {
	return []ent.Index{index.Fields("expires_at").StorageKey("idx_management_sessions_expiry")}
}
