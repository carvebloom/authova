// authova-bench measures online introspection against a real synthetic user dataset.
package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/config"
	"github.com/carvebloom/authova/internal/diagnostic"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/endpoint"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
	"github.com/carvebloom/authova/internal/storage/sqlstore"
	jose "github.com/go-jose/go-jose/v4"
)

type fixture struct {
	App      domain.App `json:"app"`
	ClientID string     `json:"client_id"`
	Secret   string     `json:"client_secret"`
	Users    []string   `json:"sample_user_ids"`
	Actual   int64      `json:"actual_users"`
	Database string     `json:"database"`
}

func prepare(ctx context.Context, store *sqlstore.Store, f fixture, lifetime time.Duration) ([]string, error) {
	scope, err := domain.AppScope(f.App.ID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(f.Users))
	err = store.App(ctx, scope, true, func(t ports.AppTx) error {
		app, e := t.App()
		if e != nil {
			return e
		}
		if app.Name != "Synthetic capacity dataset" || app.Key != f.App.Key || app.Issuer != f.App.Issuer || app.Status != "active" {
			return domain.ErrInvalid
		}
		keys, e := t.Keys()
		if e != nil {
			return e
		}
		var current domain.SigningKey
		for _, key := range keys {
			if key.Current {
				current = key
			}
		}
		private, e := x509.ParsePKCS1PrivateKey(current.Private)
		if e != nil {
			return e
		}
		signer, e := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: &jose.JSONWebKey{Key: private, KeyID: current.ID}}, (&jose.SignerOptions{}).WithType("at+jwt"))
		if e != nil {
			return e
		}
		client, e := t.Client(f.ClientID)
		if e != nil {
			return e
		}
		for _, id := range f.Users {
			user, e := t.User(id, false)
			if e != nil {
				return e
			}
			now := time.Now().UTC()
			session := domain.Session{ID: application.ID(), UserID: id, Status: "active", Epoch: user.Epoch, CreatedAt: now, ExpiresAt: now.Add(lifetime), HandleDigest: secure.Random(32), AMR: []string{"fixture"}, AuthTime: now.Unix()}
			if e = t.PutSession(session); e != nil {
				return e
			}
			token := domain.Token{ID: application.ID(), ClientID: f.ClientID, UserID: id, Subject: id, SessionID: session.ID, Created: now.Unix(), Expires: now.Add(lifetime).Unix(), Epoch: user.Epoch, Scopes: []string{"api.read"}, Audiences: client.Audiences}
			if e = t.CreateToken(token); e != nil {
				return e
			}
			payload, e := json.Marshal(map[string]any{"iss": f.App.Issuer, "sub": id, "client_id": f.ClientID, "aud": client.Audiences, "scope": "api.read", "principal_type": "user", "sid": session.ID, "jti": token.ID, "iat": token.Created, "exp": token.Expires})
			if e != nil {
				return e
			}
			signed, e := signer.Sign(payload)
			if e != nil {
				return e
			}
			serialized, e := signed.CompactSerialize()
			if e != nil {
				return e
			}
			out = append(out, serialized)
		}
		return nil
	})
	return out, err
}

func introspectionURL(a domain.App, override string) (string, error) {
	issuer, ok := endpoint.Parse(a.Issuer)
	if !ok || a.Key == "." || a.Key == ".." || a.Key == "" || strings.ContainsAny(a.Key, "/?#%") || issuer.Path != "/a/"+a.Key || issuer.RawPath != "" {
		return "", errors.New("invalid fixture issuer")
	}
	if override != "" {
		origin := strings.TrimRight(override, "/")
		if !endpoint.ValidOrigin(origin, true) {
			return "", errors.New("invalid server origin")
		}
		return origin + issuer.Path + "/oauth/introspect", nil
	}
	return a.Issuer + "/oauth/introspect", nil
}

// Include body transfer and decoding in the measured latency. Never count
// a valid JSON prefix followed by truncation or a second document as success.
func introspect(client *http.Client, target, id, secret, token string) (int, bool) {
	form := url.Values{"token": {token}}
	req, err := http.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		return 0, false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(id, secret)
	resp, err := client.Do(req)
	if err != nil {
		return 0, false
	}
	const limit = 1 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	closeErr := resp.Body.Close()
	var result struct{ Active bool }
	return resp.StatusCode, err == nil && closeErr == nil && len(b) <= limit && resp.StatusCode == http.StatusOK && json.Unmarshal(b, &result) == nil && result.Active
}

func main() {
	if err := run(); err != nil {
		diagnostic.Log(context.Background(), "benchmark", "run", err)
		os.Exit(1)
	}
}

func run() error {
	serverURL := flag.String("server-url", "", "test transport origin override; does not change issuer")
	samples := flag.Int("samples", 0, "spread-out synthetic users; 0 uses existing fixture sample")
	progress := flag.String("progress", "", "redacted one-minute JSONL output")
	file := flag.String("fixture", ".dev/load-mysql.json", "private synthetic fixture")
	qps := flag.Int("qps", 5000, "open-loop scheduled requests per second")
	duration := flag.Duration("duration", 60*time.Second, "measurement interval")
	workers := flag.Int("workers", 256, "bounded request workers")
	report := flag.String("report", "output/introspection-mysql.json", "redacted report")
	flag.Parse()
	if duration.Seconds()*float64(*qps) < 1 || *qps < 1 || *qps > 50000 || *workers < 1 || *workers > 1024 || *duration <= 0 || *duration > 24*time.Hour || *samples < 0 || *samples > 1000000 {
		return errors.New("invalid load parameters")
	}
	ctx := context.Background()
	c, e := config.Load()
	if e != nil || !c.Development {
		return errors.New("benchmark requires development configuration")
	}
	raw, e := os.ReadFile(*file)
	if e != nil {
		return diagnostic.Wrap(e, "benchmark", "read_fixture")
	}
	var f fixture
	if json.Unmarshal(raw, &f) != nil || len(f.Users) == 0 {
		return errors.New("invalid fixture")
	}
	target, err := introspectionURL(f.App, *serverURL)
	if err != nil {
		return err
	}
	actual, tokens, err := prepareFixture(ctx, c, f, *samples, *duration)
	if err != nil {
		return err
	}
	httpClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{MaxIdleConns: *workers, MaxIdleConnsPerHost: *workers, MaxConnsPerHost: *workers},
	}
	defer httpClient.CloseIdleConnections()
	var progressErr error
	var progressFile *os.File
	if *progress != "" {
		progressFile, e = os.Create(*progress)
		if e != nil {
			return diagnostic.Wrap(e, "benchmark", "open_progress")
		}
	}
	jobs := make(chan int, *workers*8)
	var started time.Time
	var dropped atomic.Int64
	stats := newMeasurements()
	var wg sync.WaitGroup
	for worker := 0; worker < *workers; worker++ {
		wg.Go(func() {
			for index := range jobs {
				mixed := uint64(index) + 0x9e3779b97f4a7c15
				mixed = (mixed ^ (mixed >> 30)) * 0xbf58476d1ce4e5b9
				mixed = (mixed ^ (mixed >> 27)) * 0x94d049bb133111eb
				mixed ^= mixed >> 31
				status, ok := introspect(httpClient, target, f.ClientID, f.Secret, tokens[mixed%uint64(len(tokens))])
				completed := time.Now()
				stats.observe(completed.Sub(arrival(started, index, *qps)), status, ok)
			}
		})
	}
	started = time.Now()
	stopProgress := make(chan struct{})
	progressDone := make(chan struct{})
	go func() {
		defer close(progressDone)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		previous := started
		for {
			select {
			case <-stopProgress:
				return
			case now := <-ticker.C:
				row := stats.window(now.Sub(started), now.Sub(previous), dropped.Load())
				var memory runtime.MemStats
				runtime.ReadMemStats(&memory)
				row["generator_heap_bytes"], row["generator_goroutines"] = memory.HeapAlloc, runtime.NumGoroutine()
				if progressFile != nil && progressErr == nil {
					progressErr = json.NewEncoder(progressFile).Encode(row)
				}
				fmt.Printf("progress: elapsed=%.0fs success=%d failed=%d dropped=%d\n", now.Sub(started).Seconds(), row["success"], row["failed"], row["queue_dropped"])
				previous = now
			}
		}
	}()
	scheduled := int(duration.Seconds() * float64(*qps))
	for index := 0; index < scheduled; index++ {
		target := arrival(started, index, *qps)
		if sleep := time.Until(target); sleep > 0 {
			time.Sleep(sleep)
		}
		select {
		case jobs <- index:
		default:
			dropped.Add(1)
		}
	}
	close(jobs)
	wg.Wait()
	elapsed := time.Since(started)
	close(stopProgress)
	<-progressDone
	if progressFile != nil {
		if err := diagnostic.Combine(progressErr, progressFile.Close(), false); err != nil {
			return diagnostic.Wrap(err, "benchmark", "write_progress")
		}
	}

	success, failed := stats.success, stats.failed
	result := map[string]any{
		"date":                            time.Now().UTC().Format(time.RFC3339),
		"database":                        c.Dialect,
		"actual_users":                    actual,
		"active_user_samples":             len(tokens),
		"fixture_token_ttl_seconds":       (*duration + 10*time.Minute).Seconds(),
		"latency_histogram":               "0.1ms bins through 1s, 1ms through 120s; explicit overflow",
		"fixture_kind":                    "synthetic valid user/session tokens with measurement-duration TTL; normal issuance/refresh tested separately",
		"go_version":                      runtime.Version(),
		"gomaxprocs":                      runtime.GOMAXPROCS(0),
		"target_qps":                      *qps,
		"scheduled":                       scheduled,
		"completed":                       success + failed,
		"success":                         success,
		"failed":                          failed,
		"queue_dropped":                   dropped.Load(),
		"measurement_seconds":             duration.Seconds(),
		"elapsed_seconds_including_drain": elapsed.Seconds(),
		"successful_qps":                  float64(success) / elapsed.Seconds(),
		"latency_ms":                      stats.totalLatency.summary(),
		"statuses":                        stats.statuses,
		"workers":                         *workers,
		"queue_capacity":                  *workers * 8,
		"latency_basis":                   "scheduled arrival through response, includes generator queue delay",
		"limitations":                     []string{"single local host/container database", "load generator shares host with server", "no HA/failover claim", "deterministic pseudorandom requests across reported sample, not all active users"},
	}
	data, e := json.MarshalIndent(result, "", "  ")
	if e != nil {
		return diagnostic.Wrap(e, "benchmark", "serialize_report")
	}
	if e = os.MkdirAll(filepath.Dir(*report), 0755); e != nil {
		return diagnostic.Wrap(e, "benchmark", "create_report_directory")
	}
	if e = os.WriteFile(*report, data, 0644); e != nil {
		return diagnostic.Wrap(e, "benchmark", "write_report")
	}
	fmt.Println(string(data))
	return nil
}

func arrival(start time.Time, index, qps int) time.Time {
	return start.Add(time.Duration(index) * time.Second / time.Duration(qps))
}

func prepareFixture(ctx context.Context, c config.Config, f fixture, samples int, duration time.Duration) (actual int64, tokens []string, runErr error) {
	vault, e := secure.NewVault(c.MasterKey)
	if e != nil {
		return 0, nil, diagnostic.Wrap(e, "benchmark", "vault")
	}
	store, e := sqlstore.Open(ctx, c.Dialect, c.DSN, c.BaseURL, vault, 8)
	if e != nil {
		return 0, nil, diagnostic.Wrap(e, "benchmark", "open_store")
	}
	defer func() { runErr = diagnostic.Combine(runErr, store.Close(), false) }()
	scope, e := domain.AppScope(f.App.ID)
	if e != nil {
		return 0, nil, diagnostic.Wrap(e, "benchmark", "fixture_scope")
	}
	actual, e = store.UserCount(ctx, scope)
	if e != nil {
		return 0, nil, diagnostic.Wrap(e, "benchmark", "count_users")
	}
	if samples > 0 {
		f.Users, e = store.SyntheticSampleIDs(ctx, scope, actual, samples)
		if e != nil {
			return 0, nil, diagnostic.Wrap(e, "benchmark", "sample_users")
		}
	}
	tokens, e = prepare(ctx, store, f, duration+10*time.Minute)
	if e != nil {
		return 0, nil, diagnostic.Wrap(e, "benchmark", "prepare_tokens")
	}
	return actual, tokens, nil
}
