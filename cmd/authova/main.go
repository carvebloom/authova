// Authova runs the core, deployment migrations, outbox worker and operator bootstrap.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/carvebloom/authova/internal/diagnostic"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/config"
	"github.com/carvebloom/authova/internal/delivery"
	"github.com/carvebloom/authova/internal/observability"
	"github.com/carvebloom/authova/internal/protocol"
	"github.com/carvebloom/authova/internal/resource"
	"github.com/carvebloom/authova/internal/runtimehttp"
	"github.com/carvebloom/authova/internal/secure"
	"github.com/carvebloom/authova/internal/securityevents"
	"github.com/carvebloom/authova/internal/storage/sqlstore"
	"github.com/carvebloom/authova/internal/transport"
)

var version = "dev"

func main() {
	defer func() {
		if v := recover(); v != nil {
			diagnostic.Panic(context.Background(), "runtime", v)
			os.Exit(1)
		}
	}()
	slog.SetDefault(slog.New(diagnostic.Handler{Next: slog.NewJSONHandler(os.Stderr, nil)}))
	if e := run(); e != nil {
		diagnostic.Log(context.Background(), "runtime", "serve", e)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return nil
	}
	if len(os.Args) == 2 && os.Args[1] == "ci-oidc-proof" {
		return ciOIDCProof(os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "schema-contract" {
		contract, err := sqlstore.BinaryContract()
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(contract)
	}
	command := "serve"
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	var expectedFrom, expectedTo int
	if command == "migrate" {
		var err error
		expectedFrom, expectedTo, err = migrationVersions(os.Args[2:])
		if err != nil {
			return err
		}
	}
	c, e := config.Load()
	if e != nil {
		return e
	}
	dsn := c.DSN
	if expectedFrom != 0 && c.MigrationDSN == "" {
		return errors.New("guarded migration requires AUTHOVA_MIGRATION_DATABASE_URL")
	}
	if command == "migrate" && c.MigrationDSN != "" {
		dsn = c.MigrationDSN
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	vault, e := c.Vault()
	if e != nil {
		return e
	}
	store, e := sqlstore.Open(ctx, c.Dialect, dsn, c.BaseURL, vault, c.Connections)
	if e != nil {
		return diagnostic.Wrap(e, "startup", "connect")
	}
	defer store.Close()
	if command == "migrate" {
		if expectedFrom != 0 {
			return store.MigrateFrom(ctx, expectedFrom, expectedTo)
		}
		return store.Migrate(ctx)
	}
	startup, startupDone := context.WithTimeout(ctx, 10*time.Second)
	e = store.CheckRuntime(startup)
	startupDone()
	if e != nil {
		return e
	}
	if command == "check-operations" {
		if len(os.Args) != 3 {
			return errors.New("expected one app ID")
		}
		if err := store.VerifyOperations(ctx, os.Args[2]); err != nil {
			return err
		}
		_, err := fmt.Fprintln(os.Stdout, `{"schema":"authova-operation-check/v1","result":"PASS"}`)
		return err
	}
	if command == "cluster-check" {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return clusterCheck(probe, store, c, os.Args[2:], os.Stdout)
	}
	if command == "schema-check" {
		_, e = fmt.Fprintln(os.Stdout, "{\"schema\":\"authova-runtime-schema/v1\",\"result\":\"PASS\"}")
		return e
	}
	if command == "rewrap" {
		return rewrap(ctx, store, os.Args[2:])
	}
	service, e := application.New(store, vault, c.BaseURL, c.Development, c.KDFConcurrency)
	if e != nil {
		return e
	}
	service.ConsoleOrigin = c.ConsoleOrigin
	defer service.UpstreamClient.CloseIdleConnections()
	return dispatchService(ctx, command, c, store, service)
}

func dispatchService(ctx context.Context, command string, c config.Config, store *sqlstore.Store, service *application.Service) error {
	var e error
	if command == "quarantine-identities" || command == "recover-user" || command == "release-recovered-app" {
		return recoverIdentities(ctx, service, command)
	}
	if command == "quarantine-agents" {
		var input struct {
			Reason  string `json:"reason"`
			Confirm string `json:"confirm"`
		}
		if e = privateInput(&input); e != nil || input.Confirm != "disable_all_agents" {
			return errors.New("quarantine-agents requires JSON reason and confirm=disable_all_agents; stop all writers and isolate ingress first")
		}
		report, err := service.Recovery().QuarantineRecoveredAgents(ctx, input.Reason)
		if err != nil {
			slog.Error("Agent quarantine incomplete; keep ingress isolated and rerun after reconciliation", "completed", report)
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if command == "recover-operator-password" {
		var input struct {
			ID       string `json:"operator_id"`
			Email    string `json:"email"`
			Password string `json:"new_password"`
			Code     string `json:"current_totp"`
			Reason   string `json:"reason"`
			Confirm  string `json:"confirm"`
		}
		if len(os.Args) != 2 || privateInput(&input) != nil || input.Confirm != "reset_password_keep_mfa" {
			return errors.New("password recovery requires confirmed private input on stdin")
		}
		return service.Recovery().RecoverOperatorPassword(ctx, input.ID, input.Email, input.Password, input.Code, input.Reason)
	}
	if command == "bootstrap" || command == "recover-operator" {
		var input struct {
			Email, Password string
			TOTPSecret      string `json:"totp_secret"`
			Role            string `json:"role"`
			Reason          string `json:"reason"`
			Confirm         string `json:"confirm"`
		}
		if e = privateInput(&input); e != nil {
			return errors.New("bootstrap requires JSON from stdin")
		}
		if command == "bootstrap" {
			e = service.Platform().Bootstrap(ctx, input.Email, input.Password, input.TOTPSecret)
		} else if input.Role != "" || input.Reason != "" || input.Confirm != "" {
			if input.Confirm != "operator_identity_and_role_verified" {
				return errors.New("operator recovery requires explicit identity and role approval")
			}
			e = service.Recovery().RecoverApprovedOperator(ctx, input.Email, input.Password, input.TOTPSecret, application.OperatorRecoveryApproval{Role: input.Role, Reason: input.Reason})
		} else {
			e = service.Recovery().RecoverOperator(ctx, input.Email, input.Password, input.TOTPSecret)
		}
		if e != nil {
			return e
		}
		slog.Info("operator bootstrap complete")
		return nil
	}
	return runRuntime(ctx, command, c, store, service)
}

func startMaintenance(ctx context.Context, service *application.Service, schedule application.ReportSchedule) func() {
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); service.Accounts().RunBanExpiry(runCtx) }()
	reports := make(chan struct{})
	go func() { defer close(reports); service.Reporting().RunReports(runCtx, schedule) }()
	return func() { cancel(); <-done; <-reports }
}

func runRuntime(ctx context.Context, command string, c config.Config, store *sqlstore.Store, service *application.Service) error {
	metrics := observability.NewMetrics()
	shutdownTrace, err := observability.ConfigureTracing(ctx, c.TraceEndpoint, "authova-"+command, c.TraceSampleRatio, c.Development)
	if err != nil {
		return err
	}
	defer func() {
		finish, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		diagnostic.Log(finish, "runtime", "shutdown", shutdownTrace(finish))
	}()
	store.ObserveTransaction = metrics.ObserveDB
	service.ObserveKDF = metrics.ObserveKDF
	service.ObserveKDFWork = metrics.ObserveKDFWork
	service.ObserveReport = metrics.ObserveReport
	var email, phone delivery.Sender
	if c.SMTPAddress != "" {
		email = delivery.SMTP{Address: c.SMTPAddress, Username: c.SMTPUsername, Password: c.SMTPPassword, From: c.SMTPFrom, Development: c.Development}
	}
	if c.SMSURL != "" {
		phone = delivery.SMS{URL: c.SMSURL, Token: c.SMSToken, Client: secure.PublicHTTPClient(c.Development)}
	}
	worker := delivery.Worker{Queue: store, Email: email, Phone: phone, Observe: metrics.ObserveDelivery}
	service.UpstreamClient.Transport = observability.HTTPTransport(service.UpstreamClient.Transport)
	if command == "cleanup" {
		removed, e := store.Cleanup(ctx, 500, 90)
		slog.Info("transient cleanup", "removed", removed)
		return e
	}
	schedule := application.ReportSchedule{
		BatchRows:  c.ReportBatchRows,
		Workers:    c.ReportWorkers,
		ActivePoll: time.Duration(c.ReportPollMS) * time.Millisecond,
	}
	if command == "worker" {
		stopMaintenance := startMaintenance(ctx, service, schedule)
		defer stopMaintenance()
		stopPoll := metrics.PollOutbox(ctx, store.OutboxStats)
		defer stopPoll()
		if c.WorkerMetricsListen != "" {
			metricsServer := &http.Server{Addr: c.WorkerMetricsListen, Handler: metrics.Handler(), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second}
			return supervise(ctx, worker.Run, func(ctx context.Context) error {
				return runtimehttp.ServeReady(ctx, metricsServer, store.CheckWriter)
			})
		}
		return worker.Run(ctx)
	}
	if command != "serve" && command != "all" {
		return errors.New("command must be serve, all, worker, migrate, bootstrap, recover-operator-password, recover-operator, quarantine-agents, quarantine-identities, recover-user, release-recovered-app, cleanup, rewrap, schema-check, schema-contract, cluster-check, check-operations, or version")
	}
	var limiter transport.Limiter
	ready := store.CheckWriter
	if c.Valkey.Address != "" {
		v, e := transport.NewValkeyLimiter(c.Valkey)
		if e != nil {
			return e
		}
		defer v.Close()
		limiter = v
		ready = func(ctx context.Context) error {
			if err := store.CheckWriter(ctx); err != nil {
				return err
			}
			return v.Health(ctx)
		}
	} else if c.Development {
		limiter = transport.NewLocalLimiter()
	} else {
		return errors.New("production requires distributed Valkey rate limiting")
	}
	resources := resource.New(c.HTTPConcurrency, c.KDFConcurrency, c.Connections, store.LoadResourceLimits)
	resources.Observe = func(kind resource.Kind, reason string) { metrics.ObserveRejection(string(kind), reason) }
	resources.ObserveWait = func(kind resource.Kind, outcome string, duration time.Duration) {
		metrics.ObserveResourceWait(string(kind), outcome, duration)
	}
	store.Admission = resources
	service.Resources = resources
	service.ChallengeLimiter = limiter
	service.ObserveChallengeLimit = func(reason string) { metrics.ObserveRejection("challenge_quota", reason) }
	stopPoll := metrics.PollOutbox(ctx, store.OutboxStats)
	defer stopPoll()
	provider, e := protocol.New(service)
	if e != nil {
		return e
	}
	events := securityevents.New(slog.New(slog.NewJSONHandler(os.Stdout, nil)), 1024)
	defer func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		diagnostic.Log(shutdown, "runtime", "shutdown", events.Shutdown(shutdown))
	}()
	api := &transport.Server{Metrics: metrics, Resources: resources, SecurityEvents: events, Service: service, Provider: provider, Limiter: limiter, EmailConfigured: email != nil, PhoneConfigured: phone != nil, MaxInflight: int64(c.HTTPConcurrency)}
	server := &http.Server{Addr: c.Listen, Handler: api.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 * 1024}
	if command == "all" {
		// Background jobs access the same store. Publish the resource manager
		// and finish all application wiring before starting either job.
		stopMaintenance := startMaintenance(ctx, service, schedule)
		defer stopMaintenance()
		return supervise(ctx, worker.Run, func(ctx context.Context) error { return runtimehttp.ServeReady(ctx, server, ready) })
	}
	slog.Info("Authova listening", "address", c.Listen, "mode", c.Mode, "version", version)
	return runtimehttp.ServeReady(ctx, server, ready)
}

// Each process component is supervised; cancellation never silently loses its peer.
func supervise(ctx context.Context, a, b func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, 2)
	launch := func(fn func(context.Context) error) {
		go func() {
			defer func() {
				if v := recover(); v != nil {
					diagnostic.Panic(ctx, "runtime", v)
					results <- diagnostic.Wrap(errors.New("component panic"), "runtime", "panic")
				}
			}()
			results <- fn(ctx)
		}()
	}
	launch(a)
	launch(b)
	first := <-results
	cancel()
	second := <-results
	if first == nil {
		return second
	}
	return diagnostic.Combine(first, second, false)
}
