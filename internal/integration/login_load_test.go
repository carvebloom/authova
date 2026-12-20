package integration

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/ports"
)

var loginSamples = flag.Int("login-samples", 4, "distinct disposable users for the login and rotation test (2..500)")

var loginWorkers = flag.Int("login-workers", 2, "parallel browser limit (1..8, also bounded by -parallel)")

// Use one application and pool but independent users, cookie jars and PKCE flows.
// Keep the default small. Set -parallel=2 for a two-client closed-loop sample.
func TestLoginAndRefreshIsolation(t *testing.T) {
	n := *loginSamples
	if n < 2 || n > 500 {
		t.Fatal("invalid login sample count")
	}
	if *loginWorkers < 1 || *loginWorkers > 8 {
		t.Fatal("invalid login worker count")
	}
	f, _ := disposableMySQLFixture(t)
	actors := make([]fixture, n)
	for i := range actors {
		actor := *f
		actor.user1.ID = application.ID()
		actor.user1.Email = fmt.Sprintf("sample-%d@example.test", i)
		err := f.store.App(t.Context(), f.scope1, true, func(tx ports.AppTx) error {
			return tx.CreateUser(actor.user1, "email", f.service.Digest(f.app1.ID, "identifier:email", actor.user1.Email))
		})
		if err != nil {
			t.Fatal(fixtureFailure("USER_CREATE", err))
		}
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal("cookie jar unavailable")
		}
		actor.http = &http.Client{Transport: f.http.Transport, Timeout: f.http.Timeout, CheckRedirect: f.http.CheckRedirect, Jar: jar}
		actors[i] = actor
	}
	login, refresh := make([]time.Duration, n), make([]time.Duration, n)
	before := f.store.Stats()
	slots := make(chan struct{}, *loginWorkers)
	var running, peak atomic.Int32
	started := time.Now()
	ok := t.Run("mysql", func(t *testing.T) {
		for i := range actors {
			t.Run(fmt.Sprintf("browser-%d", i), func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				active := running.Add(1)
				defer func() { running.Add(-1); <-slots }()
				for old := peak.Load(); active > old; old = peak.Load() {
					if peak.CompareAndSwap(old, active) {
						break
					}
				}
				actor := &actors[i]
				actor.t = t
				start := time.Now()
				status, first := actor.exchange(actor.code())
				login[i] = time.Since(start)
				if status != 200 || first.Refresh == "" || first.Access == "" {
					t.Fatalf("code exchange status %d", status)
				}
				start = time.Now()
				status, body := actor.post(actor.app1.Issuer+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {first.Refresh}}, true)
				refresh[i] = time.Since(start)
				var next tokens
				if status != 200 || json.Unmarshal(body, &next) != nil || next.Refresh == "" || next.Refresh == first.Refresh || next.Access == "" || next.Access == first.Access {
					t.Fatalf("rotation failed with status %d", status)
				}
				actor.assertOwnSubject(t, first.Access)
				actor.assertOwnSubject(t, next.Access)
			})
		}
	})
	if !ok {
		return
	}
	elapsed := time.Since(started)
	after := f.store.Stats()
	t.Logf("peak=%d completedPerSecond=%.2f", peak.Load(), float64(n)/elapsed.Seconds())
	t.Logf("samples=%d poolWaitCount=%d poolWaitSeconds=%.6f", n, after.WaitCount-before.WaitCount, after.WaitSeconds-before.WaitSeconds)
	if n >= 100 {
		for stage, times := range map[string][]time.Duration{"login": login, "refresh": refresh} {
			slices.Sort(times)
			percentile := func(p int) time.Duration { return times[(p*n+99)/100-1] }
			t.Logf("%s median=%v p95=%v p99=%v", stage, percentile(50), percentile(95), percentile(99))
		}
	}
}

func (f *fixture) assertOwnSubject(t *testing.T, token string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, f.app1.Issuer+"/userinfo", nil)
	if err != nil {
		t.Fatal("invalid userinfo request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := f.http.Do(req)
	if err != nil {
		t.Fatal("userinfo transport failure")
	}
	var info struct{ Sub string }
	decode := json.NewDecoder(resp.Body).Decode(&info)
	if closeErr := resp.Body.Close(); closeErr != nil || decode != nil || resp.StatusCode != 200 || info.Sub != f.user1.ID {
		t.Fatalf("userinfo subject mismatch or unavailable, status %d", resp.StatusCode)
	}
}
