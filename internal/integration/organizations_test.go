package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
	coreoidc "github.com/coreos/go-oidc/v3/oidc"
)

func organizationHTTP(t *testing.T, f *fixture, method, path, key string, input any) (int, []byte) {
	t.Helper()
	var raw []byte
	if input != nil {
		var e error
		raw, e = json.Marshal(input)
		if e != nil {
			t.Fatal(e)
		}
	}
	r, e := http.NewRequest(method, f.server.URL+"/api/v1/organizations"+path, bytes.NewReader(raw))
	if e != nil {
		t.Fatal(e)
	}
	r.Header.Set("Authorization", "Bearer "+f.operatorToken)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", key)
	resp, e := f.http.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer resp.Body.Close()
	b, e := io.ReadAll(resp.Body)
	if e != nil {
		t.Fatal(e)
	}
	return resp.StatusCode, b
}
func createTestOrganization(t *testing.T, f *fixture) application.OrganizationResult {
	t.Helper()
	key := "org-test-" + application.ID()
	input := map[string]any{"name": "Synthetic team", "slug": "team-" + application.ID(), "reason": "owned organization integration fixture"}
	status, b := organizationHTTP(t, f, "POST", "", key, input)
	if status != 201 {
		t.Fatalf("organization create status %d", status)
	}
	var result application.OrganizationResult
	if e := json.Unmarshal(b, &result); e != nil {
		t.Fatal(e)
	}
	status, b = organizationHTTP(t, f, "POST", "", key, input)
	var repeated application.OrganizationResult
	json.Unmarshal(b, &repeated)
	if status != 201 || repeated.Organization.ID != result.Organization.ID || repeated.App.ID != result.App.ID || result.Organization.ID == result.App.ID || result.Organization.Status != "pending_bootstrap" {
		t.Fatal("organization creation/idempotency conflates realm or bootstraps membership")
	}
	input["name"] = "Different input"
	status, _ = organizationHTTP(t, f, "POST", "", key, input)
	if status != 409 {
		t.Fatalf("idempotency input conflict status %d", status)
	}
	return result
}

// Keeps the real hosted login/code engine while allowing exact denial assertions.
func organizationCode(t *testing.T, f *fixture, scopes string) (int, string, string) {
	t.Helper()
	v := secure.Random(32)
	h := sha256.Sum256([]byte(v))
	q := url.Values{"client_id": {f.client.ClientID}, "redirect_uri": {f.server.URL + "/test-callback"}, "response_type": {"code"}, "scope": {scopes}, "state": {"test-state"}, "nonce": {"test-nonce"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(h[:])}, "code_challenge_method": {"S256"}}
	resp, e := f.http.Get(f.app1.Issuer + "/authorize?" + q.Encode())
	if e != nil {
		t.Fatal(e)
	}
	b, e := io.ReadAll(resp.Body)
	resp.Body.Close()
	if e != nil {
		t.Fatal(e)
	}
	csrf := csrfPattern.FindSubmatch(b)
	if len(csrf) != 2 {
		t.Fatalf("organization login CSRF missing, status %d", resp.StatusCode)
	}
	flow := resp.Request.URL.String()
	status, b := f.post(flow+"/password", url.Values{"_csrf": {string(csrf[1])}, "kind": {"email"}, "identifier": {"same@example.com"}, "password": {password}}, false)
	if status != 200 {
		t.Fatalf("organization password status %d", status)
	}
	csrf = csrfPattern.FindSubmatch(b)
	if len(csrf) != 2 {
		t.Fatal("organization consent CSRF missing")
	}
	r, e := http.NewRequest("POST", flow+"/complete", strings.NewReader(url.Values{"_csrf": {string(csrf[1])}}.Encode()))
	if e != nil {
		t.Fatal(e)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", f.server.URL)
	resp, e = f.http.Do(r)
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 302 {
		// Hosted forms intentionally render rejected business operations as 400.
		// Prove this is the organization policy denial, not any generic failure.
		if resp.StatusCode == http.StatusBadRequest {
			id := flow[strings.LastIndex(flow, "/")+1:]
			if e := f.store.App(context.Background(), f.scope1, false, func(tx ports.AppTx) error {
				current, err := tx.Flow(id, false)
				if err != nil {
					return err
				}
				if current.Completed || current.SessionID != "" || current.Step != "consent" || current.UserID != f.user1.ID || current.ClientID != f.client.ClientID {
					return errors.New("organization denial mutated or mismatched login flow")
				}
				_, err = application.OrganizationProof(tx, current.UserID, current.ClientID)
				if !errors.Is(err, domain.ErrForbidden) {
					return errors.New("organization rejection lacks policy denial")
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
		}
		return resp.StatusCode, "", v
	}
	location, e := url.Parse(resp.Header.Get("Location"))
	if e != nil {
		t.Fatal(e)
	}
	code := location.Query().Get("code")
	if code == "" || location.Query().Get("state") != "test-state" {
		t.Fatal("organization code/state missing")
	}
	return resp.StatusCode, code, v
}

func organizationDatabases(t *testing.T, fn func(*testing.T, *fixture)) {
	t.Helper()
	configured := false
	for _, dialect := range []string{"mysql"} {
		dsn := os.Getenv("AUTHOVA_TEST_" + strings.ToUpper(dialect) + "_DSN")
		if dsn == "" {
			continue
		}
		configured = true
		t.Run(dialect, func(t *testing.T) { fn(t, setupTransport(t, dialect, dsn, true)) })
	}
	if !configured {
		t.Skip("requires owned MySQL runtime DSNs")
	}
}

func TestOrganizationDirectoryAndOIDCLifecycle(t *testing.T) {
	organizationDatabases(t, func(t *testing.T, f *fixture) {
		ctx := coreoidc.ClientContext(context.Background(), f.http)
		// Existing unbound Apps continue authenticating without an organization claim.
		legacyCode, legacyVerifier := f.code()
		status, legacy := f.exchange(legacyCode, legacyVerifier)
		if status != 200 || !f.active(legacy.Access) {
			t.Fatal("legacy App flow changed")
		}
		legacyProvider, e := coreoidc.NewProvider(ctx, f.app1.Issuer)
		if e != nil {
			t.Fatal(e)
		}
		legacyID, e := legacyProvider.Verifier(&coreoidc.Config{ClientID: f.client.ClientID, SupportedSigningAlgs: []string{"RS256"}}).Verify(ctx, legacy.ID)
		if e != nil {
			t.Fatal(e)
		}
		var legacyClaims map[string]json.RawMessage
		if e = legacyID.Claims(&legacyClaims); e != nil {
			t.Fatal(e)
		}
		if _, exists := legacyClaims["authova_org"]; exists {
			t.Fatal("legacy App acquired an organization claim")
		}
		created := createTestOrganization(t, f)
		other := createTestOrganization(t, f)
		for _, query := range []string{"?active_only=no", "?active_only=true&active_only=false"} {
			if code, _ := organizationHTTP(t, f, "GET", query, "", nil); code != 400 {
				t.Fatalf("invalid organization filter status %d", code)
			}
		}
		for _, tc := range []struct {
			search string
			active bool
			want   int
		}{
			{created.Organization.Slug, false, 1}, {created.Organization.ID, false, 1}, {created.App.ID, false, 1}, {created.Organization.Slug, true, 0}, {"%", false, 0}, {"_", false, 0},
		} {
			query := url.Values{"search": {tc.search}}
			if tc.active {
				query.Set("active_only", "true")
			}
			status, body := organizationHTTP(t, f, "GET", "?"+query.Encode(), "", nil)
			var page domain.Page[domain.Organization]
			if status != 200 || json.Unmarshal(body, &page) != nil || len(page.Items) != tc.want || tc.want == 1 && page.Items[0].ID != created.Organization.ID {
				t.Fatalf("organization filter failed, status=%d count=%d want=%d", status, len(page.Items), tc.want)
			}
		}
		user := domain.User{ID: application.ID(), AppID: created.App.ID, Status: "active", Epoch: 1, CreatedAt: time.Now(), DisplayName: "Directory member", Email: "same@example.com", PasswordHash: f.user1.PasswordHash}
		scope, _ := domain.AppScope(created.App.ID)
		if e := f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
			return tx.CreateUser(user, "email", f.service.Digest(user.AppID, "identifier:email", user.Email))
		}); e != nil {
			t.Fatal(e)
		}
		copyFixture := *f
		copyFixture.app1 = created.App
		copyFixture.scope1 = scope
		copyFixture.user1 = user
		client := domain.Client{Name: "Organization fixture RP", Kind: "confidential", RedirectURIs: []string{f.server.URL + "/test-callback"}, Scopes: []string{"openid", "email", "profile", "offline_access"}, Audiences: []string{"urn:org-test:api"}, IntrospectionAudiences: []string{"urn:org-test:api"}, Grants: []string{"authorization_code", "refresh_token"}}
		copyFixture.client, copyFixture.secret, e = f.service.Clients().CreateClient(ctx, f.operatorToken, scope, client, "org-rp-"+application.ID())
		if e != nil {
			t.Fatal(e)
		}
		base := "/" + created.Organization.ID
		patch := func(path string, input any, want int) {
			t.Helper()
			s, _ := organizationHTTP(t, f, "PUT", path, "", input)
			if s != want {
				t.Fatalf("organization mutation wanted %d got %d", want, s)
			}
		}
		patch(base, map[string]any{"status": "active", "config_version": 1, "reason": "must not activate without owner"}, 409)
		s, _, _ := organizationCode(t, &copyFixture, "openid profile")
		if s != http.StatusBadRequest {
			t.Fatalf("nonmember authorization %d", s)
		}
		memberInput := map[string]any{"role": "owner", "status": "active", "config_version": 0, "reason": "explicit synthetic owner"}
		patch("/"+other.Organization.ID+"/members/"+user.ID, memberInput, 404)
		patch(base+"/members/"+user.ID, memberInput, 200)
		statusList, rawList := organizationHTTP(t, f, "GET", base+"/members", "", nil)
		var roster domain.Page[domain.OrganizationMember]
		if statusList != 200 || json.Unmarshal(rawList, &roster) != nil || len(roster.Items) != 1 || roster.Items[0].UserID != user.ID || roster.Items[0].DisplayName != user.DisplayName || bytes.Contains(rawList, []byte(user.Email)) {
			t.Fatal("expected only the scoped display name for the member")
		}

		patch(base, map[string]any{"status": "active", "config_version": 1, "reason": "explicit directory activation"}, 200)
		s, _, _ = organizationCode(t, &copyFixture, "openid profile")
		if s != http.StatusBadRequest {
			t.Fatalf("member without RP admission %d", s)
		}
		admitPath := base + "/members/" + user.ID + "/clients/" + copyFixture.client.ClientID
		patch(admitPath, map[string]any{"status": "active", "config_version": 0, "reason": "exact RP grant"}, 200)
		rp2, rp2Secret, e := f.service.Clients().CreateClient(ctx, f.operatorToken, scope, client, "org-other-rp-"+application.ID())
		if e != nil {
			t.Fatal(e)
		}
		denied := copyFixture
		denied.client = rp2
		denied.secret = rp2Secret
		s, _, _ = organizationCode(t, &denied, "openid profile")
		if s != http.StatusBadRequest {
			t.Fatalf("other RP admission %d", s)
		}
		code, verifier := copyFixture.code()
		status, tok := copyFixture.exchange(code, verifier)
		if status != 200 {
			t.Fatalf("organization exchange %d", status)
		}
		provider, e := coreoidc.NewProvider(ctx, copyFixture.app1.Issuer)
		if e != nil {
			t.Fatal(e)
		}
		id, e := provider.Verifier(&coreoidc.Config{ClientID: copyFixture.client.ClientID, SupportedSigningAlgs: []string{"RS256"}}).Verify(ctx, tok.ID)
		if e != nil || id.Nonce != "test-nonce" {
			t.Fatal("organization signed ID verification failed", e)
		}
		var claims struct {
			Org struct {
				Version   int    `json:"version"`
				ID        string `json:"organization_id"`
				Member    string `json:"member_id"`
				Admission string `json:"admission_id"`
			} `json:"authova_org"`
		}
		if e = id.Claims(&claims); e != nil || claims.Org.Version != 1 || claims.Org.ID != created.Organization.ID || claims.Org.Member == "" || claims.Org.Admission == "" {
			t.Fatal("organization signed binding missing or mismatched", e)
		}
		if !copyFixture.active(tok.Access) {
			t.Fatal("organization token initially inactive")
		}
		checkTeamLogin(t, ctx, &copyFixture, &denied, provider, base+"/members/"+user.ID, patch)
		heldCode, heldVerifier := copyFixture.code()
		// Revocation fences both an already-issued code and its access/refresh authority.
		patch(admitPath, map[string]any{"status": "revoked", "config_version": 1, "reason": "revoke synthetic RP"}, 200)
		status, _ = copyFixture.exchange(heldCode, heldVerifier)
		if status != 400 {
			t.Fatalf("revoked code exchange %d", status)
		}
		if copyFixture.active(tok.Access) {
			t.Fatal("revoked admission retained online token authority")
		}
		status, _ = copyFixture.post(copyFixture.app1.Issuer+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.Refresh}}, true)
		if status != 400 {
			t.Fatalf("revoked refresh %d", status)
		}
		patch(admitPath, map[string]any{"status": "active", "config_version": 2, "reason": "new synthetic admission version"}, 200)
		if copyFixture.active(tok.Access) {
			t.Fatal("regrant revived an old token version")
		}
		patch(base+"/members/"+user.ID, map[string]any{"role": "member", "status": "active", "config_version": 1, "reason": "cannot remove last owner"}, 409)
		if e = f.service.Organizations().ManageOrganization(ctx, f.operatorToken, created.Organization.ID, true, func(tx ports.AppTx, a domain.Operator, o domain.Organization) error {
			return f.service.Accounts().DisableUser(tx, a.ID, o.IdentityAppID, user.ID, "last owner disable negative")
		}); !errors.Is(e, domain.ErrConflict) {
			t.Fatal("last owner user could be disabled", e)
		}
		// A second explicit owner permits revoking the original member without ever
		// upgrading a platform operator into a directory member.
		second := user
		second.ID = application.ID()
		second.Email = "second@example.test"
		if e = f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
			return tx.CreateUser(second, "email", f.service.Digest(second.AppID, "identifier:email", second.Email))
		}); e != nil {
			t.Fatal(e)
		}
		patch(base+"/members/"+second.ID, map[string]any{"role": "owner", "status": "active", "config_version": 0, "reason": "explicit second synthetic owner"}, 200)
		code, verifier = copyFixture.code()
		status, newTokens := copyFixture.exchange(code, verifier)
		if status != 200 {
			t.Fatal("regrant did not allow a fresh code")
		}
		patch(base+"/members/"+user.ID, map[string]any{"role": "member", "status": "disabled", "config_version": 1, "reason": "revoke original synthetic member"}, 200)
		if copyFixture.active(newTokens.Access) {
			t.Fatal("revoked member retained token authority")
		}
		s, _, _ = organizationCode(t, &copyFixture, "openid profile")
		if s != http.StatusBadRequest {
			t.Fatalf("revoked member obtained code: %d", s)
		}

		// Observe lock contention using cancellation, not a fabricated database
		// result or an elapsed-time assertion. The contender callback must not run.
		entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
		go func() {
			done <- f.store.App(ctx, scope, true, func(tx ports.AppTx) error { close(entered); <-release; return nil })
		}()
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("organization lock holder did not enter")
		}
		blockedCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		called := false
		blockedErr := f.store.App(blockedCtx, scope, true, func(tx ports.AppTx) error { called = true; return nil })
		cancel()
		close(release)
		select {
		case e = <-done:
			if e != nil {
				t.Fatal(e)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("organization lock holder did not close")
		}
		if called || !errors.Is(blockedErr, context.DeadlineExceeded) {
			t.Fatal("concurrent organization writer bypassed lock/cancellation", blockedErr)
		}
		patch(base, map[string]any{"status": "disabled", "config_version": 2, "reason": "owned offline recovery fence"}, 200)
		for _, kind := range []domain.RecoveryFact{domain.RecoveryOrganizationMembers, domain.RecoveryOrganizationAdmissions} {
			for pass := 0; pass < 2; pass++ {
				if e = f.store.App(ctx, scope, true, func(tx ports.AppTx) error {
					batch, e := tx.RecoveryBatch(kind, "", 100)
					if e != nil {
						return e
					}
					if (pass == 0 && batch.Changed < 1) || (pass == 1 && batch.Changed != 0) {
						return errors.New("organization recovery batch did not fence exactly once")
					}
					return nil
				}); e != nil {
					t.Fatal(e)
				}
			}
		}
		if e = f.store.App(ctx, scope, false, func(tx ports.AppTx) error {
			member, e := tx.OrganizationMember(second.ID)
			if e != nil {
				return e
			}
			if member.Status != "disabled" {
				return errors.New("recovered organization member remained active")
			}
			original, e := tx.OrganizationMember(user.ID)
			if e != nil {
				return e
			}
			grant, e := tx.OrganizationAdmission(original.ID, copyFixture.client.ClientID)
			if e != nil {
				return e
			}
			if grant.Status != "revoked" {
				return errors.New("recovered RP admission remained active")
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}

	})
}

func checkTeamLogin(t *testing.T, ctx context.Context, source, target *fixture, provider *coreoidc.Provider, memberPath string, patch func(string, any, int)) {
	t.Helper()
	if offer := openTeamLogin(t, target, ""); offer.binding != "" {
		t.Fatal("unadmitted RP offered account reuse")
	}
	otherPath := memberPath + "/clients/" + target.client.ClientID
	patch(otherPath, map[string]any{"status": "active", "config_version": 0, "reason": "second RP for organization login"}, 200)
	for _, extra := range []string{"prompt=login", "max_age=0", "login_hint=other", "scope=openid+offline_access"} {
		if offer := openTeamLogin(t, target, extra); offer.binding != "" {
			t.Fatal("explicit authentication request offered reuse", extra)
		}
	}
	offer := openTeamLogin(t, target, "")
	if offer.binding == "" {
		t.Fatal("missing organization login offer")
	}
	otherTab := openTeamLogin(t, target, "")
	altered := offer
	altered.binding += "x"
	altered.submit(t, target, 400)
	link := offer.submit(t, target, 302)
	offer.submit(t, target, 403)    // consumed flow
	otherTab.submit(t, target, 400) // the browser now carries a different session
	if link.Query().Get("state") != "team-state" {
		t.Fatal("missing organization login state")
	}
	status, secondToken := target.exchange(link.Query().Get("code"), offer.verifier)
	if status != 200 || !target.active(secondToken.Access) {
		t.Fatalf("second RP exchange status %d", status)
	}
	if _, e := provider.Verifier(&coreoidc.Config{ClientID: target.client.ClientID}).Verify(ctx, secondToken.ID); e != nil {
		t.Fatal("second RP signature or audience mismatch")
	}
	if offer := openTeamLogin(t, target, ""); offer.binding != "" {
		t.Fatal("same RP offered cross-client login")
	}
	stale := openTeamLogin(t, source, "")
	if stale.binding == "" {
		t.Fatal("missing reverse consent")
	}
	patch(otherPath, map[string]any{"status": "revoked", "config_version": 1, "reason": "withdraw source before consent"}, 200)
	stale.submit(t, source, 400)
	if target.active(secondToken.Access) {
		t.Fatal("revoked source token active")
	}
}

type teamLoginOffer struct{ flow, csrf, binding, verifier string }

func openTeamLogin(t *testing.T, f *fixture, extra string) teamLoginOffer {
	t.Helper()
	verifier := secure.Random(32)
	hash := sha256.Sum256([]byte(verifier))
	q, err := url.ParseQuery(extra)
	if err != nil {
		t.Fatal(err)
	}
	q.Set("client_id", f.client.ClientID)
	q.Set("redirect_uri", f.server.URL+"/test-callback")
	q.Set("response_type", "code")
	if !q.Has("scope") {
		q.Set("scope", "openid profile")
	}
	q.Set("state", "team-state")
	q.Set("nonce", "team-nonce")
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(hash[:]))
	q.Set("code_challenge_method", "S256")
	resp, err := f.http.Get(f.app1.Issuer + "/authorize?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	page, err := io.ReadAll(resp.Body)
	csrf := csrfPattern.FindSubmatch(page)
	if err != nil || resp.StatusCode != 200 || len(csrf) != 2 || !bytes.Contains(page, []byte("/password")) {
		t.Fatalf("login page status %d", resp.StatusCode)
	}
	offer := teamLoginOffer{flow: resp.Request.URL.String(), csrf: string(csrf[1]), verifier: verifier}
	if match := regexp.MustCompile(`name="binding" value="([^"]+)"`).FindSubmatch(page); len(match) == 2 {
		if !bytes.Contains(page, []byte(f.client.ClientID)) || !bytes.Contains(page, []byte("读取基本资料")) {
			t.Fatal("missing target consent details")
		}
		offer.binding = string(match[1])
	}
	return offer
}
func (o teamLoginOffer) submit(t *testing.T, f *fixture, want int) *url.URL {
	t.Helper()
	body := url.Values{"_csrf": {o.csrf}, "binding": {o.binding}}
	req, err := http.NewRequest("POST", o.flow+"/organization-login", strings.NewReader(body.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", f.server.URL)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		t.Fatalf("organization login status %d want %d", resp.StatusCode, want)
	}
	if want != 302 {
		return nil
	}
	u, err := resp.Location()
	if err != nil {
		t.Fatal(err)
	}
	return u
}
