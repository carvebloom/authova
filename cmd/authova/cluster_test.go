package main

import (
	"testing"

	"github.com/carvebloom/authova/internal/config"
)

func TestPeakBudget(t *testing.T) {
	c := config.Config{Connections: 16, HTTPConcurrency: 80, KDFConcurrency: 3}
	args := []string{"--core-peak=3", "--worker-peak=2", "--reserve=10"}
	b, err := planCapacity(c, args, 90)
	if err != nil || b.PeakConnections != 80 || b.KDF != 9 || b.HTTP != 240 {
		t.Fatal(b, err)
	}
	if _, err := planCapacity(c, args, 89); err == nil {
		t.Fatal("overcommit")
	}
	for _, bad := range [][]string{nil, args[:2], {"--core-peak=1", "--reserve=10"}, append(args, "--worker-peak=-1")} {
		if _, err := planCapacity(c, bad, 100); err == nil {
			t.Fatal("invalid plan")
		}
	}
}
