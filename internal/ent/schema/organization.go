package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type Organization struct{ ent.Schema }

func (Organization) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("app_id").MaxLen(36).SchemaType(map[string]string{"postgres": "character varying(36)", "mysql": "varchar(36)"}), field.String("slug").MaxLen(63).SchemaType(map[string]string{"postgres": "character varying(63)", "mysql": "varchar(63)"}), field.String("name").MaxLen(200).SchemaType(map[string]string{"postgres": "character varying(200)", "mysql": "varchar(200)"}), field.String("status").MaxLen(24).SchemaType(map[string]string{"postgres": "character varying(24)", "mysql": "varchar(24)"}), field.Int64("config_version").SchemaType(map[string]string{"postgres": "bigint", "mysql": "bigint"})}
}

func (Organization) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id").Unique().StorageKey("organizations_app_id_key"), index.Fields("slug").Unique().StorageKey("organizations_slug_key"), index.Fields("app_id", "id").Unique().StorageKey("organizations_app_id_id_key")}
}
