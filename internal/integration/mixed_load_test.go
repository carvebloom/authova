package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Inventory is in business operations, not raw HTTP requests. Preparation,
// including login for already-active users, is outside the measured window.
var mixedOperations = [...]string{
	"login", "refresh", "userinfo", "introspect", "sessions",
	"login", "refresh", "userinfo", "introspect", "revoke",
	"login", "refresh", "userinfo", "introspect", "sessions",
	"refresh", "refresh", "userinfo", "userinfo", "userinfo",
}

type mixedActor struct {
	fixture
	token   tokens
	op      string
	elapsed time.Duration
}

func (a *mixedActor) signIn() {
	status, token := a.exchange(a.code())
	if status != 200 || token.Refresh == "" || token.Access == "" {
		a.t.Fatalf("mixed exchange status %d", status)
	}
	a.token = token
}

func (a *mixedActor) run(t *testing.T) {
	a.t = t
	start := time.Now()
	switch a.op {
	case "login":
		a.signIn()
	case "refresh":
		status, b := a.post(a.app1.Issuer+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.token.Refresh}}, true)
		var next tokens
		if status != 200 || json.Unmarshal(b, &next) != nil || next.Access == "" || next.Access == a.token.Access || next.Refresh == "" || next.Refresh == a.token.Refresh {
			t.Fatalf("mixed rotation status %d", status)
		}
		a.token = next
	case "userinfo":
		a.assertOwnSubject(t, a.token.Access)
	case "introspect":
		if !a.active(a.token.Access) {
			t.Fatal("inactive mixed token")
		}
	case "sessions", "revoke":
		a.session(t)
	default:
		t.Fatal("unrecognized mixed operation")
	}
	a.elapsed = time.Since(start)
	switch a.op {
	case "login", "refresh":
		a.assertOwnSubject(t, a.token.Access)
	case "revoke":
		if a.active(a.token.Access) {
			t.Fatal("revoked token accepted")
		}
		status, _ := a.post(a.app1.Issuer+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {a.token.Refresh}}, true)
		if status != 400 {
			t.Fatalf("revoked refresh status %d", status)
		}
	}
}

func (a *mixedActor) session(t *testing.T) {
	write := a.op == "revoke"
	err := a.service.AppManage(t.Context(), a.operatorToken, a.scope1, application.ManagementAccess{Private: true, Write: write}, func(tx ports.AppTx, op domain.Operator) error {
		accounts := a.service.Accounts()
		page, e := accounts.ManagedSessions(tx, a.user1.ID, "", 2)
		if e != nil {
			return e
		}
		if len(page.Items) != 1 || page.Items[0].Status != "active" || page.Items[0].UserID != a.user1.ID {
			return domain.ErrConflict
		}
		if !write {
			return nil
		}
		return accounts.RevokeManagedSession(tx, a.scope1.ID(), op.ID, a.user1.ID, page.Items[0].ID, "mixed load verification")
	})
	if err != nil {
		t.Fatalf("mixed session operation failed: %T", err)
	}
}

func mixedDirectory(t *testing.T, f *fixture, app domain.App, scope domain.Scope, count int, duration time.Duration) {
	reauthenticateAcceptanceOwner(t, f)
	hot := *f
	hot.app1, hot.scope1 = app, scope
	var err error
	hot.client, hot.secret, err = f.service.Clients().CreateClient(t.Context(), f.operatorToken, scope, integrationClient(f.server.URL), "idem-"+application.ID())
	if err != nil {
		t.Fatal("mixed client creation")
	}
	const n = 200
	ids, err := f.store.SyntheticSampleIDs(t.Context(), scope, int64(count), n)
	if err != nil || len(ids) != n {
		t.Fatal("mixed population")
	}
	actors := make([]mixedActor, n)
	for i := range actors {
		a := &actors[i]
		a.fixture = hot
		a.op = mixedOperations[i%len(mixedOperations)]
		a.user1.ID, a.user1.AppID, a.user1.Email = ids[i], app.ID, fmt.Sprintf("load-%d@example.test", int64(i)*int64(count)/n)
		// Rotate the two cold-tenant positions so each operation sees both tenants.
		if (i+2*(i/20))%20 < 2 {
			a.fixture = *f
			a.user1.ID, a.user1.Email = application.ID(), fmt.Sprintf("cold-%d@example.test", i)
			err = f.store.App(t.Context(), f.scope1, true, func(tx ports.AppTx) error {
				return tx.CreateUser(a.user1, "email", f.service.Digest(f.app1.ID, "identifier:email", a.user1.Email))
			})
			if err != nil {
				t.Fatal("cold account")
			}
		}
		jar, _ := cookiejar.New(nil)
		a.http = &http.Client{Transport: f.http.Transport, Timeout: f.http.Timeout, CheckRedirect: f.http.CheckRedirect, Jar: jar}
	}
	if !t.Run("warm", func(t *testing.T) {
		for i := range actors {
			if actors[i].op != "login" {
				t.Run(fmt.Sprint(i), func(t *testing.T) { t.Parallel(); actors[i].t = t; actors[i].signIn() })
			}
		}
	}) {
		return
	}
	if !t.Run("overlap", func(t *testing.T) {
		t.Run("directory", func(t *testing.T) { t.Parallel(); exerciseDirectoryLoad(t, f, scope, count, duration) })
		t.Run("traffic", func(t *testing.T) {
			t.Parallel()
			before := f.store.Stats()
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			start := time.Now()
			if !t.Run("requests", func(t *testing.T) {
				for i := range actors {
					t.Run(fmt.Sprint(i), func(t *testing.T) { t.Parallel(); actors[i].run(t) })
				}
			}) {
				return
			}
			runtime.ReadMemStats(&m1)
			after := f.store.Stats()
			t.Logf("mixed completed=%d elapsed=%v poolWait=%d gc=%d allocBytes=%d", n, time.Since(start), after.WaitCount-before.WaitCount, m1.NumGC-m0.NumGC, m1.TotalAlloc-m0.TotalAlloc)
		})
	}) {
		return
	}
	for _, op := range []string{"login", "refresh", "userinfo", "introspect", "sessions", "revoke"} {
		for _, tenant := range []string{"hot", "cold"} {
			var samples []time.Duration
			for _, a := range actors {
				if a.op == op && (tenant == "hot") == (a.scope1 == scope) {
					samples = append(samples, a.elapsed)
				}
			}
			slices.Sort(samples)
			if len(samples) == 0 || samples[0] <= 0 {
				t.Fatal("missing mixed samples")
			}
			t.Logf("mixed %s %s count=%d p95=%s p99=%s", tenant, op, len(samples), samples[(len(samples)*95-1)/100], samples[(len(samples)*99-1)/100])
		}
	}
}
