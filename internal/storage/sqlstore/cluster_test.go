package sqlstore

import "testing"

func TestOfflineSchemaContract(t *testing.T) {
	c, err := BinaryContract()
	if err != nil || c.Version != schemaVersion || len(c.Catalog) != 64 {
		t.Fatal(c, err)
	}
}
