package integration

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/protocol"
	"github.com/carvebloom/authova/internal/storage/sqlstore"
	"github.com/carvebloom/authova/internal/transport"
)

// A peer shares the issuer, key material and MySQL database, but constructs
// its own pool, service, limiter, provider and key cache.
func startReplica(t *testing.T, f *fixture) (*httptest.Server, *sqlstore.Store) {
	t.Helper()
	return startReplicaSized(t, f, 8, 2, nil)
}

func startReplicaSized(t *testing.T, f *fixture, connections, slots int, configure func(*transport.Server, *sqlstore.Store)) (*httptest.Server, *sqlstore.Store) {
	t.Helper()
	store, err := sqlstore.Open(t.Context(), "mysql", os.Getenv("AUTHOVA_TEST_MYSQL_DSN"), f.server.URL, f.service.Vault, connections)
	if err != nil {
		t.Fatal("open replica pool")
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error("close replica pool")
		}
	})
	if err = store.CheckRuntime(t.Context()); err != nil {
		t.Fatal("invalid replica runtime")
	}
	service, err := application.New(store, f.service.Vault, f.server.URL, true, slots)
	if err != nil {
		t.Fatal("create replica service")
	}
	t.Cleanup(service.UpstreamClient.CloseIdleConnections)
	provider, err := protocol.New(service)
	if err != nil {
		t.Fatal("create replica provider")
	}
	service.ChallengeLimiter = transport.NewLocalLimiter()
	api := &transport.Server{Service: service, Provider: provider, Limiter: service.ChallengeLimiter}
	if configure != nil {
		configure(api, store)
	}
	server := httptest.NewServer(api.Handler())
	t.Cleanup(server.Close)
	return server, store
}

func TestTwoCoreReplicas(t *testing.T) {
	base, _ := disposableMySQLFixture(t)
	t.Run("mysql", func(t *testing.T) {
		local := *base
		local.t = t
		f := &local
		peer, store := startReplica(t, f)
		prefix := "/a/" + f.app1.Key + "/oauth/"
		endpoints := [2]string{f.server.URL + prefix, peer.URL + prefix}
		code, verifier := f.code()
		issued := raceGrant(t, f, endpoints, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {f.server.URL + "/test-callback"}})
		checkReplicaReaders(t, f, endpoints, issued.Access, true)
		refreshed := raceGrant(t, f, endpoints, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {issued.Refresh}})
		if refreshed.Refresh == issued.Refresh || refreshed.Access == issued.Access {
			t.Fatal("rotation reused a credential")
		}
		for _, endpoint := range endpoints {
			checkReplicaActive(t, f, endpoint, issued.Access, false)
		}
		checkReplicaReaders(t, f, endpoints, refreshed.Access, false)

		// An unavailable authority cannot be replaced by previously cached proofs.
		status, fresh := f.exchange(f.code())
		if status != 200 || fresh.Access == "" {
			t.Fatal("fresh authorization failed")
		}
		checkReplicaActive(t, f, endpoints[1], fresh.Access, true)
		if err := store.Close(); err != nil {
			t.Fatal("close failed replica")
		}
		status, body := f.post(endpoints[1]+"introspect", url.Values{"token": {fresh.Access}}, true)
		var result struct{ Active bool }
		if status != http.StatusServiceUnavailable || json.Unmarshal(body, &result) != nil || result.Active {
			t.Fatalf("offline replica introspection status %d", status)
		}
		checkReplicaActive(t, f, endpoints[0], fresh.Access, true)
		peer.Close()
		restarted, _ := startReplica(t, f)
		checkReplicaActive(t, f, restarted.URL+prefix, fresh.Access, true)
		checkReplicaActive(t, f, restarted.URL+prefix, refreshed.Access, false)
	})
}

// Synchronize readers at a subtest boundary. No reader may observe stale
// authority once both token requests have returned, even on the winning peer.
func checkReplicaReaders(t *testing.T, f *fixture, endpoints [2]string, access string, want bool) {
	t.Helper()
	if !t.Run(fmt.Sprintf("active=%t", want), func(t *testing.T) {
		for i := range 16 {
			t.Run(fmt.Sprintf("reader-%d", i), func(t *testing.T) {
				t.Parallel()
				reader := *f
				reader.t = t
				checkReplicaActive(t, &reader, endpoints[i%len(endpoints)], access, want)
			})
		}
	}) {
		t.FailNow()
	}
}

func checkReplicaActive(t *testing.T, f *fixture, endpoint, access string, want bool) {
	t.Helper()
	status, body := f.post(endpoint+"introspect", url.Values{"token": {access}}, true)
	var result struct {
		Active *bool
		Sub    string
	}
	if status != 200 || json.Unmarshal(body, &result) != nil || result.Active == nil || *result.Active != want || (want && result.Sub != f.user1.ID) || (!want && result.Sub != "") {
		t.Fatalf("replica authority mismatch, status %d, expected active=%t", status, want)
	}
}

func raceGrant(t *testing.T, f *fixture, endpoints [2]string, form url.Values) tokens {
	t.Helper()
	var results [2]struct {
		status int
		tokens
		Error string
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, endpoint := range endpoints {
		wg.Go(func() {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint+"token", strings.NewReader(form.Encode()))
			if err != nil {
				t.Error("build request")
				return
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.SetBasicAuth(f.client.ClientID, f.secret)
			client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			<-start
			resp, err := client.Do(req)
			if err != nil {
				t.Error("grant request failed")
				return
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if closeErr := resp.Body.Close(); err != nil || closeErr != nil || json.Unmarshal(body, &results[i]) != nil {
				t.Error("invalid grant response")
				return
			}
			results[i].status = resp.StatusCode
		})
	}
	close(start)
	wg.Wait()
	good, bad := results[0], results[1]
	if bad.status == 200 {
		good, bad = bad, good
	}
	if good.status != 200 || good.Refresh == "" || good.Access == "" || good.Error != "" || bad.status != 400 || bad.Error != "invalid_grant" || bad.tokens != (tokens{}) {
		t.Fatalf("%s: expected one grant and one invalid_grant, statuses %d/%d, denial matched=%t", form.Get("grant_type"), good.status, bad.status, bad.Error == "invalid_grant")
	}
	return good.tokens
}
