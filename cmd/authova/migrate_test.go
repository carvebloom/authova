package main

import "testing"

func TestMigrationVersions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		from    int
		to      int
		wantErr bool
	}{
		{name: "existing command"},
		{name: "guarded transition", args: []string{"--expect-from=1", "--expect-to=2"}, from: 1, to: 2},
		{name: "missing target", args: []string{"--expect-from=1"}, wantErr: true},
		{name: "duplicate", args: []string{"--expect-from=1", "--expect-from=2"}, wantErr: true},
		{name: "initialization", args: []string{"--expect-from=0", "--expect-to=1"}, wantErr: true},
		{name: "replay", args: []string{"--expect-from=2", "--expect-to=2"}, wantErr: true},
		{name: "skipped version", args: []string{"--expect-from=1", "--expect-to=3"}, wantErr: true},
		{name: "noncanonical", args: []string{"--expect-from=01", "--expect-to=2"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			from, to, err := migrationVersions(tc.args)
			if (err != nil) != tc.wantErr || from != tc.from || to != tc.to {
				t.Fatalf("migrationVersions returned %d, %d, %v", from, to, err)
			}
		})
	}
}
