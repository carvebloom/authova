package sqlstore

import (
	"cmp"
	"hash/crc32"
	"slices"
	"strings"
)

type counterKey struct {
	day    int64
	shard  uint32
	metric string
}

// Collect only within one account mutation, audit event or bounded seed batch.
// A counter is never committed independently of its authoritative row.
type counterChanges map[counterKey]int

func (c counterChanges) add(user string, day int64, metric string, delta int) {
	if delta != 0 {
		c[counterKey{day, crc32.ChecksumIEEE([]byte(user)) % 32, metric}] += delta
	}
}

// Acquire counter rows in primary key order for all writers, including seeding.
func (t *tx) applyCounts(changes counterChanges) error {
	keys := make([]counterKey, 0, len(changes))
	for k, v := range changes {
		if v != 0 {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.SortFunc(keys, func(a, b counterKey) int {
		return cmp.Or(cmp.Compare(a.day, b.day), cmp.Compare(a.shard, b.shard), cmp.Compare(a.metric, b.metric))
	})
	args := make([]any, 0, len(keys)*5)
	for _, k := range keys {
		args = append(args, t.app, k.day, k.shard, k.metric, changes[k])
	}
	values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?),", len(keys)), ",")
	return t.exec("INSERT INTO ops_counts(app_id,bucket,shard,metric,amount) VALUES "+values+" AS incoming ON DUPLICATE KEY UPDATE amount=ops_counts.amount+incoming.amount", args...)
}
