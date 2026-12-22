package sqlstore

import (
	"crypto/sha256"
	"encoding/hex"

	catalog "github.com/carvebloom/authova/internal/migrations"
)

// RolloutContract can be compared between binaries without loading secrets.
// The sole supported schema is the clean version accepted by CheckRuntime.
type RolloutContract struct {
	Version int    `json:"schema_version"`
	Catalog string `json:"mysql_catalog_sha256"`
}

func BinaryContract() (RolloutContract, error) {
	if err := catalog.Validate("mysql"); err != nil {
		return RolloutContract{}, err
	}
	names, err := catalog.Names("mysql")
	if err != nil {
		return RolloutContract{}, err
	}
	data, err := catalog.Files.ReadFile("sql/mysql/atlas.sum")
	if err != nil {
		return RolloutContract{}, err
	}
	sum := sha256.Sum256(data)
	return RolloutContract{len(names), hex.EncodeToString(sum[:])}, nil
}
