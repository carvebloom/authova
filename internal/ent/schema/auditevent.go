package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

type AuditEvent struct{ ent.Schema }

func (AuditEvent) Fields() []ent.Field {
	return []ent.Field{field.String("id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.String("app_id").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}),
		field.Int64("created_at").SchemaType(map[string]string{"mysql": "bigint"}),
		field.Bytes("payload").SchemaType(map[string]string{"mysql": "longblob"}),
		field.String("action_key").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "\"\""})),
		field.String("actor_key").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "\"\""})),
		field.String("subject_key").MaxLen(36).SchemaType(map[string]string{"mysql": "varchar(36)"}).Annotations(entsql.DefaultExprs(map[string]string{"mysql": "\"\""})),
	}
}
func (AuditEvent) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "audit_events"}}
}

func (AuditEvent) Indexes() []ent.Index {
	return []ent.Index{index.Fields("app_id", "created_at", "id").StorageKey("audit_events_created_at_id_idx"),
		index.Fields("app_id", "actor_key", "created_at", "id").StorageKey("audit_events_actor_idx"),
		index.Fields("app_id", "subject_key", "created_at", "id").StorageKey("audit_events_subject_idx"),
		index.Fields("app_id", "action_key", "created_at", "id").StorageKey("audit_events_action_idx"),
	}
}
