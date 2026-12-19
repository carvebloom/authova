package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AuthorizationCode struct{ ent.Schema }

func (AuthorizationCode) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(64).StorageKey("digest").SchemaType(map[string]string{"mysql": "varchar(64)"}),
		field.String("app_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.String("flow_id").MaxLen(64).SchemaType(map[string]string{"mysql": "varchar(64)"}),
		field.Int64("expires_at").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Int8("used").SchemaType(map[string]string{"mysql": "tinyint"})}
}
func (AuthorizationCode) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "codes"}}
}

func (AuthorizationCode) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id", "expires_at").StorageKey("idx_codes_expiry")}
}
