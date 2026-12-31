package integration

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

var loginHot = flag.Int("login-hot-percent", 50, "first app traffic share (50, 90 or 100)")

func loginAppIndex(i int) int {
	switch *loginHot {
	case 100:
		return 0
	case 90:
		return i % 10 / 9
	default:
		return i % 2
	}
}

var loginSamples = flag.Int("login-samples", 4, "distinct disposable users for the login and rotation test (2..500)")

var loginWorkers = flag.Int("login-workers", 2, "parallel browser limit (1..200, also bounded by -parallel)")

var loginSustained = flag.Bool("login-sustained", false, "require 2000 successful managed flows on the same pools")
var loginPeer = flag.Bool("login-peer", false, "alternate real HTTP requests across two managed Core servers")
var loginP95 = flag.Duration("login-p95-limit", 0, "optional end-to-end login p95 budget; implies strict completion")
var refreshP95 = flag.Duration("refresh-p95-limit", 0, "optional rotation p95 budget; implies strict completion")
var loginStrict = flag.Bool("login-strict", false, "require all attempted logins to complete without retries")
var loginSlots = flag.Int("login-slots", 4, "per Core password slots including management (4..9)")
var loginAppSlots = flag.Int("login-app-slots", 2, "per App password slots (1..4)")
var loginManaged = flag.Bool("login-managed", false, "use Core shared resource admission and explicit KDF budgets")
var loginBurst = flag.Bool("login-burst", false, "two apps and counted KDF overload, requires >8 workers")

// Use one application and pool but independent users, cookie jars and PKCE flows.
// Keep the default small. Set -parallel=2 for a two-client closed-loop sample.
func TestLoginAndRefreshIsolation(t *testing.T) {
	if *loginSlots < 4 || *loginSlots > 9 || *loginAppSlots < 1 || *loginAppSlots > 4 || *loginAppSlots >= *loginSlots || (!*loginManaged && (*loginSlots != 4 || *loginAppSlots != 2)) {
		t.Fatal("invalid managed login budgets")
	}
	n := *loginSamples
	budgeted := *loginP95 > 0 || *refreshP95 > 0
	if *loginP95 < 0 || *refreshP95 < 0 || (budgeted && (n < 100 || !*loginBurst)) {
		t.Fatal("latency limit requires a burst with at least 100 samples")
	}
	if *loginSustained {
		if !*loginManaged || !*loginBurst || n != 2000 {
			t.Fatal("sustained profile requires managed burst and 2000 samples")
		}
	} else if n < 2 || n > 500 {
		t.Fatal("invalid login sample count")
	}
	if *loginWorkers < 1 || *loginWorkers > 200 {
		t.Fatal("invalid login worker count")
	}
	burst := *loginBurst
	if *loginPeer && (!*loginManaged || !burst) {
		t.Fatal("-login-peer requires -login-managed and -login-burst")
	}
	if burst != (*loginWorkers > 8) || burst && n < *loginWorkers {
		t.Fatal("use -login-burst only with 9..200 workers and at least one sample per worker")
	}
	if burst {
		// Registered before the fixture so cleanup runs after its HTTP server
		// and SQL pool. Each idle MySQL connection owns a watcher goroutine.
		baseline := runtime.NumGoroutine()
		t.Cleanup(func() {
			deadline := time.Now().Add(3 * time.Second)
			for runtime.NumGoroutine() > baseline && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			delta := runtime.NumGoroutine() - baseline
			t.Logf("postClose goroutineDelta=%d", delta)
			if delta > 0 {
				t.Error("goroutines retained after fixture shutdown")
			}
		})
	}
	slotsPerCore := 0
	if *loginManaged {
		slotsPerCore = *loginSlots
	}
	if *loginHot != 50 && (!burst || (*loginHot != 90 && *loginHot != 100)) {
		t.Fatal("invalid hot profile")
	}
	var edge *processEdge
	if *processCore != "" {
		if !*loginManaged || !burst || *loginPeer || !*loginStrict {
			t.Fatal("process profile requires managed strict burst without peer")
		}
		edge = &processEdge{}
	}
	f, observer := disposableMySQLWithEdge(t, slotsPerCore, edge)
	if *loginManaged {
		configureLoginLimits(t, f)
	}
	other := *f
	var unavailable, rejected, finished atomic.Int32
	var proofTime atomic.Int64
	f.service.ObserveKDF = func(d time.Duration, e error) {
		if errors.Is(e, domain.ErrKDFCapacity) {
			unavailable.Add(1)
		}
		if e == nil {
			proofTime.Add(int64(d))
		}
	}
	var byApp [2]atomic.Int32
	if burst {
		other.app1, other.scope1, other.user1 = f.app2, f.scope2, f.user2
		var err error
		other.client, other.secret, err = f.service.Clients().CreateClient(t.Context(), f.operatorToken, f.scope2, integrationClient(f.server.URL), "idem-"+application.ID())
		if err != nil {
			t.Fatal("second application client")
		}
	}
	var a, b *coreChild
	if edge != nil {
		a = edge.launch(t, f, 0)
		b = edge.launch(t, f, 1)
	}
	probe := newLoginProbe(t, f)
	actors := make([]fixture, n)
	for i := range actors {
		actor := *f
		if burst && loginAppIndex(i) == 1 {
			actor = other
		}
		actor.user1.ID = application.ID()
		actor.user1.Email = fmt.Sprintf("sample-%d@example.test", i)
		err := f.store.App(t.Context(), actor.scope1, true, func(tx ports.AppTx) error {
			return tx.CreateUser(actor.user1, "email", f.service.Digest(actor.app1.ID, "identifier:email", actor.user1.Email))
		})
		if err != nil {
			t.Fatal(fixtureFailure("USER_CREATE", err))
		}
		jar, err := cookiejar.New(nil)
		if err != nil {
			t.Fatal("cookie jar unavailable")
		}
		actor.http = &http.Client{Transport: probe.transport(i), Timeout: f.http.Timeout, CheckRedirect: f.http.CheckRedirect, Jar: jar}
		actors[i] = actor
	}
	login, refresh := make([]time.Duration, n), make([]time.Duration, n)
	if edge == nil {
		probe.measure(t)
	}
	if *observeRoundTrip {
		stop := watchRoundTrip(t, observer)
		defer stop()
	}
	before := probe.stats()
	slots := make(chan struct{}, *loginWorkers)
	var running, peak atomic.Int32
	var mem runtime.MemStats
	if burst && edge == nil {
		runtime.ReadMemStats(&mem)
	}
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
				code, verifier, loginStatus := actor.attemptLogin("openid email profile offline_access")
				if burst && loginStatus == http.StatusServiceUnavailable {
					rejected.Add(1)
					return
				}
				if loginStatus != http.StatusOK {
					t.Fatalf("password login status %d", loginStatus)
				}
				status, first := actor.exchange(code, verifier)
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
				byApp[loginAppIndex(i)].Add(1)
				actor.assertOwnSubject(t, first.Access)
				actor.assertOwnSubject(t, next.Access)
				if burst && !actor.active(next.Access) {
					t.Fatal("inactive refreshed access")
				}
				if done := finished.Add(1); *loginSustained && done%250 == 0 {
					t.Logf("flowWindow completed=%d elapsed=%v", done, time.Since(started))
				}
			})
		}
	})
	if !ok {
		return
	}
	elapsed := time.Since(started)
	if burst && edge == nil {
		var end runtime.MemStats
		runtime.ReadMemStats(&end)
		t.Logf("allocBytesPerAttempt=%d gcCycles=%d", (end.TotalAlloc-mem.TotalAlloc)/uint64(n), end.NumGC-mem.NumGC)
	}
	after := probe.stats()
	completed := n - int(rejected.Load())
	if (*loginStrict || *loginSustained || budgeted) && completed != n {
		t.Errorf("strict load lost %d flows", n-completed)
	}
	if completed == 0 || unavailable.Load() != rejected.Load() {
		t.Fatalf("KDF rejections %d vs HTTP unavailable %d", unavailable.Load(), rejected.Load())
	}
	if burst {
		if byApp[0].Load() == 0 || (*loginHot != 100 && byApp[1].Load() == 0) || int(peak.Load()) != *loginWorkers {
			t.Error("burst did not exercise both applications at requested concurrency")
		}
		t.Logf("twoAppCompletions=%d,%d", byApp[0].Load(), byApp[1].Load())
		f.http.CloseIdleConnections()
		if edge == nil {
			probe.verify(t, n)
			t.Logf("poolWait observation open=%d idle=%d inUse=%d", after.Open, after.Idle, after.InUse)
			if after.InUse != 0 {
				t.Fatal("pool still in use after completed clients")
			}
		}
	}
	if edge == nil {
		t.Logf("timing=proof_including_wait mean=%v", time.Duration(proofTime.Load()/int64(completed)))
	}
	t.Logf("rejected=%d completed=%d", rejected.Load(), completed)
	t.Logf("peak=%d completedPerSecond=%.2f", peak.Load(), float64(completed)/elapsed.Seconds())
	if edge == nil {
		t.Logf("samples=%d poolWaitCount=%d poolWaitSeconds=%.6f", n, after.WaitCount-before.WaitCount, after.WaitSeconds-before.WaitSeconds)
	}
	if n >= 100 {
		for stage, times := range map[string][]time.Duration{"login": login, "refresh": refresh} {
			times = slices.DeleteFunc(times, func(v time.Duration) bool { return v == 0 })
			if len(times) != completed {
				t.Fatal("missing measurement")
			}
			slices.Sort(times)
			percentile := func(p int) time.Duration { return times[(p*completed+99)/100-1] }
			t.Logf("%s median=%v p95=%v p99=%v", stage, percentile(50), percentile(95), percentile(99))
			limit := *loginP95
			if stage == "refresh" {
				limit = *refreshP95
			}
			if limit > 0 && percentile(95) > limit {
				t.Errorf("%s p95 %v exceeds %v", stage, percentile(95), limit)
			}
		}
	}
	if edge != nil && !t.Failed() {
		edge.lifecycle(t, f, a, b)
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
