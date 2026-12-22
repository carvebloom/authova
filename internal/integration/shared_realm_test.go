package integration

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	oidc "github.com/coreos/go-oidc/v3/oidc"
)

func TestSharedRealmIsolation(t *testing.T) {
	organizationDatabases(t, func(t *testing.T, f *fixture) {
		ctx := oidc.ClientContext(t.Context(), f.http)
		first := createTestOrganization(t, f)
		scope, _ := domain.AppScope(first.App.ID)
		user := domain.User{ID: application.ID(), AppID: first.App.ID, Status: "active", Epoch: 1, CreatedAt: time.Now(), DisplayName: "Shared member", Email: "same@example.com", PasswordHash: f.user1.PasswordHash}
		if err := f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
			return tx.CreateUser(user, "email", f.service.Digest(user.AppID, "identifier:email", user.Email))
		}); err != nil {
			t.Fatal(err)
		}
		put := func(path string, body map[string]any, want int) {
			t.Helper()
			body["reason"] = "isolated realm fixture"
			status, _ := organizationHTTP(t, f, "PUT", "/"+path, "", body)
			if status != want {
				t.Fatalf("organization change: got %d want %d", status, want)
			}
		}
		activate := func(org string) {
			t.Helper()
			put(org, map[string]any{"status": "active", "config_version": 1}, 409)
			put(org+"/members/"+user.ID, map[string]any{"role": "owner", "status": "active", "config_version": 0}, 200)
			put(org, map[string]any{"status": "active", "config_version": 1}, 200)
		}
		activate(first.Organization.ID)
		body := map[string]any{"name": "Sibling", "slug": "sibling-" + application.ID(), "share_realm_with": first.Organization.ID, "reason": "isolated shared realm"}
		key := application.ID()
		status, data := organizationHTTP(t, f, "POST", "", key, body)
		var second application.OrganizationResult
		if status != 201 || json.Unmarshal(data, &second) != nil || second.Organization.ID == first.Organization.ID || second.App.ID != first.App.ID || second.App.Issuer != first.App.Issuer || second.Organization.IdentityAppID != first.App.ID {
			t.Fatalf("shared realm mismatch: %d", status)
		}
		delete(body, "share_realm_with")
		if status, _ = organizationHTTP(t, f, "POST", "", key, body); status != 409 {
			t.Fatal("idempotency ignored realm")
		}
		activate(second.Organization.ID)
		checkExchangeFence(t, f, scope)
		checkReportFence(t, f, scope)
		checkReportClaimIsolation(t, f, scope)
		provider, err := oidc.NewProvider(ctx, first.App.Issuer)
		if err != nil {
			t.Fatal(err)
		}
		orgs := [2]string{first.Organization.ID, second.Organization.ID}
		var peers [2]fixture
		var tokensByOrg [2]tokens
		path := func(org, client string) string { return org + "/members/" + user.ID + "/clients/" + client }
		for i, org := range orgs {
			peer := *f
			peer.scope1, peer.user1, peer.app1 = scope, user, first.App
			client := domain.Client{Name: "Bound project", Kind: "confidential", RedirectURIs: []string{f.server.URL + "/test-callback"}, Scopes: []string{"openid", "email", "profile", "offline_access"}, Audiences: []string{"urn:org-test:api"}, IntrospectionAudiences: []string{"urn:org-test:api"}, Grants: []string{"authorization_code", "refresh_token"}}
			peer.client, peer.secret, err = f.service.Clients().CreateClient(ctx, f.operatorToken, scope, client, application.ID())
			if err != nil {
				t.Fatal(err)
			}
			put(path(orgs[1-i], peer.client.ClientID), map[string]any{"status": "revoked", "config_version": 0}, 409)
			status, empty := organizationHTTP(t, f, "GET", "/"+org+"/members?client_id="+peer.client.ClientID, "", nil)
			var before struct {
				Grants []domain.OrganizationClientAdmission `json:"admissions"`
			}
			if status != 200 || json.Unmarshal(empty, &before) != nil || before.Grants == nil || len(before.Grants) != 0 {
				t.Fatalf("missing explicit empty grant list, status %d", status)
			}
			grant := map[string]any{"status": "active", "config_version": 0}
			put(path(org, peer.client.ClientID), grant, 200)
			put(path(orgs[1-i], peer.client.ClientID), grant, 409)
			status, data := organizationHTTP(t, f, "GET", "/"+org+"/members?limit=5&client_id="+peer.client.ClientID, "", nil)
			var roster struct {
				Client string                               `json:"admission_client_id"`
				Items  []domain.OrganizationMember          `json:"items"`
				Grants []domain.OrganizationClientAdmission `json:"admissions"`
			}
			if status != 200 || json.Unmarshal(data, &roster) != nil || roster.Client != peer.client.ClientID || len(roster.Items) != 1 || len(roster.Grants) != 1 || roster.Grants[0].MemberID != roster.Items[0].ID || roster.Grants[0].OrganizationID != org {
				t.Fatalf("batch roster invalid, status %d", status)
			}
			if status, _ := organizationHTTP(t, f, "GET", "/"+orgs[1-i]+"/members?client_id="+peer.client.ClientID, "", nil); status != 403 {
				t.Fatalf("sibling client query status %d", status)
			}
			response, issued := peer.exchange(peer.code())
			if response != 200 || !peer.active(issued.Access) {
				t.Fatalf("issue for organization %d: %d", i, response)
			}
			id, e := provider.Verifier(&oidc.Config{ClientID: peer.client.ClientID, SupportedSigningAlgs: []string{"RS256"}}).Verify(ctx, issued.ID)
			if e != nil {
				t.Fatal("signed ID rejected")
			}
			var claims struct {
				Org struct {
					ID string `json:"organization_id"`
				} `json:"authova_org"`
			}
			if id.Subject != user.ID || id.Claims(&claims) != nil || claims.Org.ID != org {
				t.Fatal("wrong signed admission")
			}
			peers[i], tokensByOrg[i] = peer, issued
		}
		if err = f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
			if !errors.Is(application.ProtectOrganizationOwner(tx, user.ID), domain.ErrConflict) {
				return domain.ErrForbidden
			}
			detail, e := application.UserProjectPage(tx, user.ID, "", 1)
			if e != nil || len(detail.Memberships) != 2 || len(detail.Items) != 1 || detail.Next != detail.Items[0].ID || detail.Items[0].ClientStatus != "active" {
				return domain.ErrUnavailable
			}
			second, e := application.UserProjectPage(tx, user.ID, detail.Next, 1)
			if e != nil || len(second.Items) != 1 || second.Next != "" || second.Items[0].ID <= detail.Next || second.Items[0].Organization == detail.Items[0].Organization {
				return domain.ErrUnavailable
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		put(path(orgs[0], peers[0].client.ClientID), map[string]any{"status": "revoked", "config_version": 1}, 200)
		put(path(orgs[1], peers[0].client.ClientID), map[string]any{"status": "active", "config_version": 0}, 409)
		for i := range peers {
			checkReplicaActive(t, &peers[i], first.App.Issuer+"/oauth/", tokensByOrg[i].Access, i == 1)
		}
	})
}

// A second exchange must be able to enter while the first holds its policy
// lock. A directory writer must wait, then be admitted after the first commits.
func checkExchangeFence(t *testing.T, f *fixture, scope domain.Scope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	noop := func(ports.AppTx) error { return nil }
	err := f.store.TokenExchange(ctx, scope, func(ports.AppTx) error {
		if e := f.store.TokenExchange(ctx, scope, noop); e != nil {
			return e
		}
		blocked, stop := context.WithTimeout(ctx, 300*time.Millisecond)
		defer stop()
		entered := false
		err := f.store.App(blocked, scope, true, func(ports.AppTx) error { entered = true; return nil })
		if entered || err == nil || blocked.Err() != context.DeadlineExceeded {
			return errors.New("directory writer escaped exchange fence")
		}
		return nil
	})
	if err != nil {
		t.Fatal("concurrent exchange fence", err)
	}
	if err = f.store.App(ctx, scope, true, noop); err != nil {
		t.Fatal("writer remained blocked", err)
	}
}

// Exercise real lock compatibility on an occupied realm, including both
// cancellation directions. A standalone app would have no directory rows.
func checkReportFence(t *testing.T, f *fixture, scope domain.Scope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	blocked := func(run func(context.Context, func() error) error) error {
		wait, stop := context.WithTimeout(ctx, 300*time.Millisecond)
		defer stop()
		entered := false
		err := run(wait, func() error { entered = true; return nil })
		if entered || err == nil || wait.Err() != context.DeadlineExceeded {
			return errors.New("writer and report overlapped")
		}
		return nil
	}
	err := f.store.ReportBatch(ctx, scope, func(tx ports.ReportWorkerTx) error {
		if _, wide := tx.(ports.AppTx); wide {
			return errors.New("report exposes whole writer")
		}
		if e := f.store.TokenExchange(ctx, scope, func(ports.AppTx) error { return nil }); e != nil {
			return e
		}
		return blocked(func(c context.Context, enter func() error) error {
			return f.store.App(c, scope, true, func(ports.AppTx) error { return enter() })
		})
	})
	if err != nil {
		t.Fatal("report fence", err)
	}
	err = f.store.App(ctx, scope, true, func(ports.AppTx) error {
		return blocked(func(c context.Context, enter func() error) error {
			return f.store.ReportBatch(c, scope, func(ports.ReportWorkerTx) error { return enter() })
		})
	})
	if err != nil {
		t.Fatal("reverse report fence", err)
	}
	if err = f.service.Reporting().ProcessReports(ctx, scope); err != nil {
		t.Fatal("report remained blocked", err)
	}
}

// Keep the first claim open while a second worker selects another queued job.
// Cancel the synthetic jobs to avoid handing these probes to a real worker.
func checkReportClaimIsolation(t *testing.T, f *fixture, scope domain.Scope) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ids := [2]string{application.ID(), application.ID()}
	err := f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
		for _, id := range ids {
			payload, err := json.Marshal(map[string]string{"id": id, "maker": "claim-test"})
			if err != nil {
				return err
			}
			if err = tx.SaveWork(ports.Work{ID: id, Kind: domain.WorkExport, State: domain.Queued, Expires: time.Now().Add(time.Hour).Unix(), Payload: payload}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	err = f.store.ReportBatch(ctx, scope, func(first ports.ReportWorkerTx) error {
		a, err := first.NextWork(now)
		if err != nil {
			return err
		}
		err = f.store.ReportBatch(ctx, scope, func(second ports.ReportWorkerTx) error {
			b, err := second.NextWork(now)
			if err != nil {
				return err
			}
			if !((a.ID == ids[0] && b.ID == ids[1]) || (a.ID == ids[1] && b.ID == ids[0])) {
				return errors.New("workers did not claim distinct queued jobs")
			}
			b.State = domain.Canceled
			return second.SaveWork(b)
		})
		if err != nil {
			return err
		}
		a.State = domain.Canceled
		return first.SaveWork(a)
	})
	if err != nil {
		t.Fatal("queue claim isolation", err)
	}
}
