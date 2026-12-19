// authova-load creates an explicitly synthetic data set in development mode only.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"log/slog"
	"os"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/config"
	"github.com/carvebloom/authova/internal/diagnostic"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
	"github.com/carvebloom/authova/internal/storage/sqlstore"
)

func main() {
	if err := run(); err != nil {
		diagnostic.Log(context.Background(), "load", "run", err)
		os.Exit(1)
	}
}

func run() (runErr error) {
	count := flag.Int("users", 12000000, "synthetic users (development only)")
	input := flag.String("operator-file", ".dev/bootstrap.json", "private operator credential file")
	resume := flag.String("resume-app", "", "resume a synthetic App id after a failed fixture generation")
	output := flag.String("output", ".dev/load.json", "private fixture output")
	flag.Parse()
	if *count < 1 {
		return diagnostic.Wrap(domain.ErrInvalid, "load", "count")
	}
	if _, err := os.Lstat(*output); !os.IsNotExist(err) {
		return diagnostic.Wrap(domain.ErrInvalid, "load", "output_exists")
	}
	ctx := context.Background()
	c, e := config.Load()
	if e != nil || !c.Development {
		return diagnostic.Wrap(domain.ErrInvalid, "load", "development_config")
	}
	vault, e := secure.NewVault(c.MasterKey)
	if e != nil {
		return diagnostic.Wrap(e, "load", "vault")
	}
	store, e := sqlstore.Open(ctx, c.Dialect, c.DSN, c.BaseURL, vault, 8)
	if e != nil {
		return diagnostic.Wrap(e, "load", "store")
	}
	defer func() { runErr = diagnostic.Combine(runErr, store.Close(), false) }()
	service, e := application.New(store, vault, c.BaseURL, true, 2)
	if e != nil {
		return diagnostic.Wrap(e, "load", "service")
	}
	data, e := os.ReadFile(*input)
	if e != nil {
		return diagnostic.Wrap(e, "load", "read_operator")
	}
	var operator struct {
		Email, Password string
		Secret          string `json:"totp_secret"`
	}
	if json.Unmarshal(data, &operator) != nil {
		return diagnostic.Wrap(domain.ErrInvalid, "load", "operator_input")
	}
	token, _, _, e := service.Platform().LoginOperator(ctx, operator.Email, operator.Password, secure.TOTP(operator.Secret, time.Now().Unix()/30))
	if e != nil {
		return diagnostic.Wrap(e, "load", "authenticate")
	}
	defer func() {
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := service.Platform().LogoutOperator(end, token)
		runErr = diagnostic.Combine(runErr, diagnostic.Wrap(err, "load", "logout"), false)
	}()
	var app domain.App
	if *resume != "" {
		e = store.Platform(ctx, false, func(t ports.PlatformTx) error { var err error; app, err = t.App(*resume, false); return err })
		if e == nil && app.Name != "Synthetic capacity dataset" {
			return diagnostic.Wrap(domain.ErrInvalid, "load", "not_synthetic")
		}
	} else {
		app, e = service.CreateApp(ctx, token, "Synthetic capacity dataset", "load-"+application.ID()[:8])
	}
	if e != nil {
		return diagnostic.Wrap(e, "load", "app")
	}
	scope, e := domain.AppScope(app.ID)
	if e != nil {
		return diagnostic.Wrap(e, "load", "scope")
	}
	client, secret, e := service.Clients().CreateClient(ctx, token, scope, domain.Client{Name: "Capacity resource", Kind: "confidential", Scopes: []string{"api.read"}, Audiences: []string{"urn:authova:capacity"}, IntrospectionAudiences: []string{"urn:authova:capacity"}, Grants: []string{"client_credentials"}}, "capacity-"+application.ID())
	if e != nil {
		return diagnostic.Wrap(e, "load", "client")
	}
	hash, e := service.HashPassword(ctx, secure.Random(32))
	if e != nil {
		return diagnostic.Wrap(e, "load", "hash")
	}
	start := time.Now()
	slog.Info("synthetic load started", "users", *count, "database", c.Dialect)
	samples, e := store.LoadSyntheticUsers(ctx, scope, *count, hash, func(done int) {
		slog.Info("synthetic load progress", "users", done, "elapsed", time.Since(start).Round(time.Second))
	})
	if e != nil {
		return diagnostic.Wrap(e, "load", "seed")
	}
	actual, e := store.UserCount(ctx, scope)
	if e != nil {
		return diagnostic.Wrap(e, "load", "count")
	}
	result := map[string]any{"app": app, "client_id": client.ClientID, "client_secret": secret, "sample_user_ids": samples, "actual_users": actual, "seed_seconds": time.Since(start).Seconds(), "database": c.Dialect}
	data, e = json.MarshalIndent(result, "", "  ")
	if e != nil {
		return diagnostic.Wrap(e, "load", "encode")
	}
	if e = writeFixture(*output, data); e != nil {
		return diagnostic.Wrap(e, "load", "write_fixture")
	}
	slog.Info("synthetic load complete", "actual_users", actual, "elapsed", time.Since(start).Round(time.Second))
	return nil
}

func writeFixture(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	return diagnostic.Combine(err, f.Close(), false)
}
