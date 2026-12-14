package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type OrganizationToken struct{ ent.Schema }

func (OrganizationToken) Fields() []ent.Field {
	return []ent.Field{field.String("id").StorageKey("token_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("app_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("organization_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("member_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("admission_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.Int64("organization_version"), field.Int64("member_version"), field.Int64("admission_version")}
}
func (OrganizationToken) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "organization_tokens"}}
}

func (OrganizationToken) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id", "organization_id", "member_id").StorageKey("org_tokens_org_member"), index.Fields("app_id", "admission_id").StorageKey("org_tokens_admission")}
}
