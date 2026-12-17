package application

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

type accountGrantSource struct {
	rows    []domain.AgentGrant
	filter  domain.AgentFilter
	batches [][]string
	names   map[string]string
}

func (r *accountGrantSource) AgentGrants(f domain.AgentFilter) ([]domain.AgentGrant, error) {
	r.filter = f
	return r.rows, nil
}
func (r *accountGrantSource) AgentNames(ids []string) (map[string]string, error) {
	r.batches = append(r.batches, slices.Clone(ids))
	return r.names, nil
}

func TestAccountGrantPageBatchesOnlyVisibleAgents(t *testing.T) {
	now := time.Unix(100, 0)
	r := &accountGrantSource{
		rows: []domain.AgentGrant{
			{ID: "1", UserID: "u", AgentID: "a", Status: "active", Expires: 101},
			{ID: "2", UserID: "u", AgentID: "b", Status: "active", Expires: 100},
			{ID: "3", UserID: "u", AgentID: "a", Status: "revoked", Expires: 101},
			{ID: "4", UserID: "u", AgentID: "c"},
		},
		names: map[string]string{"a": "first", "b": "second"},
	}
	page, err := readAccountGrants(r, "u", "previous", 3, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.filter.UserID != "u" || r.filter.After != "previous" || r.filter.Limit != 4 || page.Next != "3" || len(page.Items) != 3 {
		t.Fatal("wrong principal, window or cursor")
	}
	if len(r.batches) != 1 || !slices.Equal(r.batches[0], []string{"a", "b"}) {
		t.Fatal("expected one disjoint name lookup without the lookahead row")
	}
	for i, item := range page.Items {
		if item.Grant.ID != r.rows[i].ID || item.Name != r.names[r.rows[i].AgentID] || item.Live != (i == 0) {
			t.Fatalf("wrong order, name or expiry at %d", i)
		}
	}
	delete(r.names, "b")
	page, err = readAccountGrants(r, "u", "previous", 3, now)
	if !errors.Is(err, domain.ErrNotFound) || page.Next != "" || len(page.Items) != 0 {
		t.Fatal("partial page returned on missing agent")
	}
}

func TestAccountGrantPageRejectsForeignUserBeforeNameLookup(t *testing.T) {
	r := &accountGrantSource{rows: []domain.AgentGrant{{UserID: "other", AgentID: "foreign"}}}
	if _, err := readAccountGrants(r, "u", "", 100, time.Time{}); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	r.rows = nil
	if page, err := readAccountGrants(r, "u", "", 100, time.Time{}); err != nil || len(page.Items) != 0 || page.Next != "" {
		t.Fatal("empty page")
	}
	if len(r.batches) != 0 {
		t.Fatal("unexpected name lookup")
	}
}
