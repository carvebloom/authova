package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

type ManagementSession struct{ ent.Schema }

func (ManagementSession) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(64).StorageKey("digest").SchemaType(map[string]string{"mysql": "varchar(64)"}),
		field.String("operator_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.Int64("expires_at").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Int16("revoked").SchemaType(map[string]string{"mysql": "smallint"}),
		field.Bytes("payload").SchemaType(map[string]string{"mysql": "longblob"})}
}
func (ManagementSession) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "management_sessions"}}
}
