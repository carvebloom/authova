package schemaplan

import (
	"testing"

	"ariga.io/atlas/sql/schema"
)

func TestForeignKeyArity(t *testing.T) {
	for _, refs := range [][]string{nil, {"id", "extra"}} {
		s := schema.New("fixture").AddTables(schema.NewTable("child").AddColumns(schema.NewIntColumn("id", "int")), schema.NewTable("parent").AddColumns(schema.NewIntColumn("id", "int")))
		specs := map[string]tableSpec{"child": {ForeignKeys: []foreignKeySpec{{Name: "fk", Table: "parent", Columns: []string{"id"}, References: refs}}}}
		if err := bindForeignKeys(s, []string{"child"}, specs); err == nil {
			t.Fatal("accepted mismatched foreign key")
		}
	}
}
