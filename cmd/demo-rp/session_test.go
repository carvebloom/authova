package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestLocalLogoutInvalidatesSessionBeforeProviderRedirect(t *testing.T) {
	const origin = "http://localhost:18188"
	a := app{Key: "demo", Issuer: "http://localhost:18180/a/demo"}
	before := session{App: a.Key, CSRF: "fixture", Expires: time.Now().Add(time.Hour)}
	p := relyingParty{config: configuration{Origin: origin, Apps: []app{a}}, sessions: map[string]session{"current": before}}
	request := func(method, path, originHeader, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, origin+"/apps/demo/"+path, strings.NewReader(url.Values{"csrf": {csrf}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", originHeader)
		r.AddCookie(&http.Cookie{Name: "av_rp_session_demo", Value: "current"})
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct{ path, from, csrf string }{
		{"logout", "http://localhost:18189", before.CSRF},
		{"logout?csrf=fixture", origin, ""},
	} {
		if w := request("POST", tc.path, tc.from, tc.csrf); w.Code != 403 || len(p.sessions) != 1 {
			t.Fatal("unbound logout")
		}
	}
	if w := request("GET", "home", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `action="/apps/demo/logout" method="post"`) {
		t.Fatal("missing local logout form")
	}
	w := request("POST", "logout", origin, before.CSRF)
	cookies := w.Result().Cookies()
	if w.Code != 303 || w.Header().Get("Location") != a.Issuer+"/ui/logout" || len(cookies) != 1 || cookies[0].MaxAge >= 0 || cookies[0].Path != "/apps/demo" {
		t.Fatal("logout response")
	}
	if _, ok := p.commitRefresh("current", before, &oauth2.Token{}); ok {
		t.Fatal("late refresh restored local session")
	}
	if w = request("GET", "home", "", ""); w.Code != 302 || w.Header().Get("Location") != "/" {
		t.Fatal("logged-out session still valid")
	}
}

func TestRefreshCommitChecksSnapshot(t *testing.T) {
	before := session{Expires: time.Now().Add(time.Hour)}
	p := relyingParty{sessions: map[string]session{"id": before}}
	next, ok := p.commitRefresh("id", before, &oauth2.Token{AccessToken: "new", RefreshToken: "rotated"})
	if !ok || next.Access != "new" || next.Refresh != "rotated" {
		t.Fatal("rotation failed")
	}
	if _, ok := p.commitRefresh("id", before, &oauth2.Token{}); ok || p.sessions["id"] != next {
		t.Fatal("stale rotation overwrote newer state")
	}
}

func TestCallbackRejectsMissingBrowserBinding(t *testing.T) {
	p := relyingParty{config: configuration{Apps: []app{{Key: "demo"}}}, flows: map[string]pending{"flow": {App: "demo"}}}
	req := httptest.NewRequest("GET", "/apps/demo/callback?state=flow", nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != 403 || len(p.flows) != 1 {
		t.Fatal("unbound callback consumed pending flow")
	}
}
