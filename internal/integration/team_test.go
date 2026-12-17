package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/sdk/login"
	"github.com/coreos/go-oidc/v3/oidc"
)

func teamPage(t *testing.T, f *fixture, address string, want int) (string, string) {
	t.Helper()
	resp, e := f.http.Get(address)
	if e != nil {
		t.Fatal("hosted page unavailable")
	}
	defer resp.Body.Close()
	body, e := io.ReadAll(resp.Body)
	if e != nil || resp.StatusCode != want {
		t.Fatalf("hosted page status %d want %d", resp.StatusCode, want)
	}
	if want != 200 {
		return "", ""
	}
	match := csrfPattern.FindSubmatch(body)
	if len(match) != 2 {
		t.Fatal("missing CSRF")
	}
	return resp.Request.URL.String(), string(match[1])
}

func mailCode(t *testing.T, f *fixture, email, pattern string) string {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for batch := 0; batch < 50; batch++ {
		msgs, err := f.store.LeaseMessages(context.Background(), ports.DeliveryLeaseRequest{Limit: 100, AppLimit: 100})
		if err != nil || len(msgs) == 0 {
			break
		}
		for _, m := range msgs {
			if m.AppID == f.app1.ID && m.Destination == email {
				match := re.FindStringSubmatch(m.Body)
				if len(match) == 2 {
					return match[1]
				}
			}
		}
	}
	t.Fatal("expected synthetic delivery missing")
	return ""
}

func TestTeamInvitationAndSDK(t *testing.T) {
	organizationDatabases(t, func(t *testing.T, original *fixture) {
		ctx := oidc.ClientContext(context.Background(), original.http)
		org := createTestOrganization(t, original)
		admin := *original
		admin.app1 = org.App
		admin.scope1, _ = domain.AppScope(org.App.ID)
		admin.user1.ID = application.ID()
		admin.user1.AppID = org.App.ID
		if e := admin.store.App(ctx, admin.scope1, true, func(tx ports.AppTx) error {
			return tx.CreateUser(admin.user1, "email", admin.service.Digest(org.App.ID, "identifier:email", admin.user1.Email))
		}); e != nil {
			t.Fatal(fixtureFailure("OWNER", e))
		}
		var err error
		c := domain.Client{Name: "Team portal", Kind: "confidential", RedirectURIs: []string{admin.server.URL + "/test-callback"}, Scopes: []string{"openid", "profile", "email", "offline_access"}, Audiences: []string{"urn:team:api"}, IntrospectionAudiences: []string{"urn:team:api"}, Grants: []string{"authorization_code", "refresh_token"}}
		admin.client, admin.secret, err = admin.service.Clients().CreateClient(ctx, admin.operatorToken, admin.scope1, c, "team-"+application.ID())
		if err != nil {
			t.Fatal(fixtureFailure("RP", err))
		}
		base := "/" + org.Organization.ID
		path := base + "/members/" + admin.user1.ID
		for _, step := range []struct {
			path    string
			version int
			role    string
		}{{path, 0, "owner"}, {base, 1, ""}, {path + "/clients/" + admin.client.ClientID, 0, ""}} {
			body := map[string]any{"status": "active", "config_version": step.version, "reason": "synthetic team setup"}
			if step.role != "" {
				body["role"] = step.role
			}
			if status, _ := organizationHTTP(t, &admin, "PUT", step.path, "", body); status != 200 {
				t.Fatalf("setup %d", status)
			}
		}
		first, v := admin.code()
		status, tok := admin.exchange(first, v)
		if status != 200 || !admin.active(tok.Access) {
			t.Fatal("first team login")
		}
		teamURL := org.App.Issuer + "/ui/account/team"
		_, csrf := teamPage(t, &admin, teamURL, 200)
		email := "invite-" + application.ID() + "@example.test"
		invite := func(action string) string {
			t.Helper()
			status, _ := admin.post(teamURL, url.Values{"_csrf": {csrf}, "action": {action}, "email": {email}}, false)
			if status != 200 {
				t.Fatalf("team %s status %d", action, status)
			}
			if action == "cancel" {
				return ""
			}
			return mailCode(t, &admin, email, `invitation code: ([A-Za-z0-9_-]{24})`)
		}
		if status, _ = admin.post(teamURL, url.Values{"_csrf": {"wrong"}, "action": {"invite"}, "email": {email}}, false); status != 403 {
			t.Fatal("missing team CSRF check")
		}
		old := invite("invite")
		invite("cancel")
		rp, err := login.New(ctx, login.Config{Issuer: org.App.Issuer, ClientID: admin.client.ClientID, ClientSecret: admin.secret, RedirectURI: c.RedirectURIs[0], OrganizationID: org.Organization.ID})
		if err != nil {
			t.Fatal(err)
		}
		address, binding, err := rp.Begin()
		if err != nil {
			t.Fatal(err)
		}
		member := admin
		browser := *admin.http
		browser.Jar, _ = cookiejar.New(nil)
		member.http = &browser
		flow, token := teamPage(t, &member, address, 200)
		post := func(action string, form url.Values, want int) string {
			t.Helper()
			form.Set("_csrf", token)
			status, b := member.post(flow+"/"+action, form, false)
			if status != want {
				t.Fatalf("member %s status %d want %d", action, status, want)
			}
			if csrf := csrfPattern.FindSubmatch(b); len(csrf) == 2 {
				token = string(csrf[1])
			}
			return string(b)
		}
		html := post("challenges", url.Values{"channel": {"email"}, "purpose": {"register"}, "destination": {email}}, 200)
		challenge := regexp.MustCompile(`name="challenge_id" value="([^"]+)"`).FindStringSubmatch(html)
		if len(challenge) != 2 {
			t.Fatal("missing challenge")
		}
		post("verify", url.Values{"challenge_id": {challenge[1]}, "code": {mailCode(t, &member, email, `verification code: ([0-9]{6})`)}}, 200)
		if !strings.Contains(post("register", url.Values{"password": {password}, "display_name": {"Invited member"}}, 200), "邀请码") {
			t.Fatal("missing invitation form")
		}
		post("complete", url.Values{"invitation": {old}}, 400)
		previous := invite("invite")
		current := invite("invite")
		post("complete", url.Values{"invitation": {previous}}, 400)
		req, _ := http.NewRequest("POST", flow+"/complete", strings.NewReader(url.Values{"_csrf": {token}, "invitation": {current}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", admin.server.URL)
		resp, err := member.http.Do(req)
		if err != nil {
			t.Fatal("accept failed")
		}
		resp.Body.Close()
		if resp.StatusCode != 302 {
			t.Fatalf("accept status %d", resp.StatusCode)
		}
		callback, err := resp.Location()
		if err != nil {
			t.Fatal("missing callback")
		}
		back, _ := http.NewRequest("GET", callback.String(), nil)
		if _, err = rp.Finish(ctx, back); err == nil {
			t.Fatal("missing binding accepted")
		}
		back.AddCookie(binding)
		principal, check, err := rp.FinishWithStatus(ctx, back)
		if err != nil || principal.OrganizationID != org.Organization.ID || principal.MemberID == "" || principal.Subject == "" {
			t.Fatal("signed SDK callback", err)
		}
		if ok, e := check(ctx); e != nil || !ok {
			t.Fatal("online check denied")
		}
		if _, err = rp.Finish(ctx, back); err == nil {
			t.Fatal("callback replay")
		}
		teamPage(t, &member, teamURL, 403)
		var user string
		if err = admin.store.App(ctx, admin.scope1, false, func(tx ports.AppTx) error {
			u, e := tx.FindUser("email", admin.service.Digest(org.App.ID, "identifier:email", email))
			if e != nil {
				return e
			}
			user = u.ID
			m, e := tx.OrganizationMember(user)
			if e != nil {
				return e
			}
			if m.Role != "member" || m.ID != principal.MemberID {
				return domain.ErrForbidden
			}
			_, e = application.OrganizationProof(tx, user, admin.client.ClientID)
			return e
		}); err != nil {
			t.Fatal(fixtureFailure("MEMBER", err))
		}
		revoke := url.Values{"_csrf": {csrf}, "action": {"access"}, "member_version": {"1"}, "grant_version": {"1"}, "user": {user}, "status": {"revoked"}, "reason": {"project permission withdrawn"}}
		if status, _ = admin.post(teamURL, revoke, false); status != 200 {
			t.Fatalf("revoke %d", status)
		}
		if ok, e := check(ctx); e != nil || ok {
			t.Fatal("online revocation not observed")
		}
		if status, _ = admin.post(teamURL, revoke, false); status != 409 {
			t.Fatalf("stale grant status %d", status)
		}
		// A second session must not displace the first one's token until logout-all.
		second, v := admin.code()
		status, tok2 := admin.exchange(second, v)
		if status != 200 || !admin.active(tok.Access) || !admin.active(tok2.Access) {
			t.Fatal("independent sessions")
		}
		logout, logoutCSRF := teamPage(t, &admin, org.App.Issuer+"/ui/logout", 200)
		if status, _ = admin.post(logout, url.Values{"_csrf": {logoutCSRF}, "scope": {"all"}}, false); status != 200 {
			t.Fatalf("logout %d", status)
		}
		if admin.active(tok.Access) || admin.active(tok2.Access) {
			t.Fatal("logout retained online access")
		}
		teamPage(t, &admin, teamURL, 401)
		status, body := admin.post(org.App.Issuer+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok.Refresh}}, true)
		var failure struct {
			Code string `json:"error"`
		}
		if status != 400 || json.Unmarshal(body, &failure) != nil || failure.Code != "invalid_grant" {
			t.Fatalf("refresh after logout %d", status)
		}
	})
}
