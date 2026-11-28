package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type OrganizationMember struct{ ent.Schema }

func (OrganizationMember) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("app_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("organization_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("user_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("role").MaxLen(16).SchemaType(map[string]string{"postgres": "character varying(16)", "mysql": "varchar(16)"}), field.String("status").MaxLen(16).SchemaType(map[string]string{"postgres": "character varying(16)", "mysql": "varchar(16)"}), field.Int64("config_version").SchemaType(map[string]string{"postgres": "bigint", "mysql": "bigint"})}
}

func (OrganizationMember) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id", "user_id").Unique().StorageKey("org_members_user_key"), index.Fields("app_id", "organization_id", "id").Unique().StorageKey("org_members_org_id_key")}
}
