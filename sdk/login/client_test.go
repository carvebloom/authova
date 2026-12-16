package login

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestInvalidIssuer(t *testing.T) {
	for _, issuer := range []string{"http://example.test/a/x", "https://example.test/a/..", "https://example.test/a/x%2Fy", "https://example.test/a/x?", "https://user@example.test/a/x", "https://example.test/a/"} {
		if _, err := New(context.Background(), Config{Issuer: issuer, ClientID: "test", ClientSecret: "test", RedirectURI: "https://rp.example.test/cb"}); err != ErrConfig {
			t.Fatal("invalid issuer accepted")
		}
	}
}

func TestBrowserBinding(t *testing.T) {
	c := &Client{pending: map[string]pending{}, oauth: oauth2.Config{ClientID: "client", Endpoint: oauth2.Endpoint{AuthURL: "https://example.test/login"}}}
	raw, cookie, err := c.Begin()
	if err != nil || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.MaxAge != 600 {
		t.Fatal("unsafe binding")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("invalid authorization URL")
	}
	q := u.Query()
	p := c.pending[cookie.Value]
	if p.state == "" || p.nonce == "" || p.state == p.nonce || q.Get("state") != p.state || q.Get("nonce") != p.nonce || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") != oauth2.S256ChallengeFromVerifier(p.verifier) {
		t.Fatal("invalid authorization request")
	}
	for _, suffix := range []string{"&error=denied", "&state=another", "&code=another", "&iss=other", "&bad=%zz", "duplicate-cookie", "wrong-state"} {
		r := httptest.NewRequest("GET", "https://rp.example.test/cb?code=code&state="+p.state, nil)
		r.AddCookie(cookie)
		switch suffix {
		case "duplicate-cookie":
			r.AddCookie(cookie)
		case "wrong-state":
			r.URL.RawQuery = "code=code&state=other"
		default:
			r.URL.RawQuery += suffix
		}
		if _, err := c.Finish(context.Background(), r); err != ErrLogin || len(c.pending) != 1 {
			t.Fatal("malformed callback consumed binding")
		}
	}
	p.expires = time.Now().Add(-time.Second)
	c.pending[cookie.Value] = p
	r := httptest.NewRequest("GET", "https://rp.example.test/cb?code=code&state="+p.state, nil)
	r.AddCookie(cookie)
	if _, err := c.Finish(context.Background(), r); err != ErrLogin || len(c.pending) != 0 {
		t.Fatal("expired binding")
	}
}

func TestStatusWatch(t *testing.T) {
	notified := 0
	var check StatusCheck = func(context.Context) (bool, error) { return false, nil }
	if e := check.Watch(context.Background(), time.Minute, func() { notified++ }); e != nil || notified != 1 {
		t.Fatal("expected one inactive notification")
	}
	check = func(context.Context) (bool, error) { return false, ErrStatus }
	if e := check.Watch(context.Background(), time.Minute, func() { notified++ }); e != ErrStatus || notified != 1 {
		t.Fatal("unknown reported as inactive")
	}
}
