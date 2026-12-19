package domain

import "testing"

func TestPageFromRows(t *testing.T) {
	id := func(s string) string { return s }
	for _, n := range []int{-1, 0, 1} {
		p := PageFromRows(nil, n, id)
		if p.Items == nil || len(p.Items) != 0 || p.NextCursor != nil {
			t.Fatal("empty page must encode as []")
		}
	}
	rows := []string{"a", "b", "c"}
	p := PageFromRows(rows, 2, id)
	if len(p.Items) != 2 || p.NextCursor == nil || *p.NextCursor != "b" {
		t.Fatal("cursor should be last visible row")
	}
	p.Items = append(p.Items, "d")
	if rows[2] != "c" {
		t.Fatal("append corrupted lookahead")
	}
	if PageFromRows(rows, 3, id).NextCursor != nil {
		t.Fatal("spurious final cursor")
	}
}
