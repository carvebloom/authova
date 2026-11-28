package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type OrganizationClientAdmission struct{ ent.Schema }

func (OrganizationClientAdmission) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("app_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("organization_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("member_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("client_id").MaxLen(64).SchemaType(map[string]string{"postgres": "character varying(64)", "mysql": "varchar(64)"}), field.String("status").MaxLen(16).SchemaType(map[string]string{"postgres": "character varying(16)", "mysql": "varchar(16)"}), field.Int64("config_version").SchemaType(map[string]string{"postgres": "bigint", "mysql": "bigint"})}
}

func (OrganizationClientAdmission) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id", "member_id", "client_id").Unique().StorageKey("org_admissions_member_client_key"), index.Fields("app_id", "organization_id", "member_id").StorageKey("org_admissions_org_member")}
}
