package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"

	"github.com/carvebloom/authova/internal/config"
	"github.com/carvebloom/authova/internal/storage/sqlstore"
)

// The peak includes the surge and any draining replicas still holding pools.
// all-mode processes share one pool and count once in the Core population.
type capacity struct {
	PeakConnections int `json:"peak_connections"`
	Reserve         int `json:"reserved_connections"`
	Limit           int `json:"mysql_max_connections"`
	HTTP            int `json:"core_http_slots"`
	KDF             int `json:"core_kdf_slots"`
}

func planCapacity(c config.Config, args []string, limit int) (capacity, error) {
	fs := flag.NewFlagSet("cluster-check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cores := fs.Int("core-peak", 0, "peak Core or all processes")
	workers := fs.Int("worker-peak", -1, "peak standalone workers")
	reserve := fs.Int("reserve", 0, "connections outside service pools")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *cores < 1 || *cores > 10000 || *workers < 0 || *workers > 10000 || *reserve < 1 || *reserve >= limit {
		return capacity{}, errors.New("cluster-check requires --core-peak, --worker-peak and --reserve")
	}
	plan := capacity{(*cores + *workers) * c.Connections, *reserve, limit, *cores * c.HTTPConcurrency, *cores * c.KDFConcurrency}
	if plan.PeakConnections > limit-plan.Reserve {
		return plan, errors.New("peak pool budget exceeds MySQL capacity")
	}
	return plan, nil
}

func clusterCheck(ctx context.Context, store *sqlstore.Store, c config.Config, args []string, w io.Writer) error {
	limit, err := store.ConnectionLimit(ctx)
	if err != nil {
		return err
	}
	plan, err := planCapacity(c, args, limit)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(plan)
}
