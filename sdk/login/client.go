// Package login provides server-side authorization code login for Authova.
// Use one Client per confidential RP, never share its secret with a browser.
package login

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

var (
	ErrConfig = errors.New("invalid Authova login configuration")
	ErrLogin  = errors.New("login rejected by Authova")
	ErrBusy   = errors.New("too many pending logins")
)

type Config struct {
	Issuer, ClientID, ClientSecret, RedirectURI string
	// When set, require an active admission signed for this exact organization.
	OrganizationID string
}

// Identity is the result of a verified interactive login, not an API token.
// Persist the (Issuer,Subject) pair. Assign business roles separately.
type Identity struct {
	Issuer, Subject, OrganizationID, MemberID string
	ExpiresAt                                 time.Time
}

type pending struct {
	state, nonce, verifier string
	expires                time.Time
}

type Client struct {
	httpClient           *http.Client
	mu                   sync.Mutex
	pending              map[string]pending
	oauth                oauth2.Config
	verifier             *oidc.IDTokenVerifier
	issuer, organization string
}

func New(ctx context.Context, c Config) (*Client, error) {
	issuer, e := url.Parse(c.Issuer)
	if e != nil || issuer.Scheme != "https" || issuer.Hostname() == "" || issuer.User != nil || issuer.RawQuery != "" || issuer.ForceQuery || strings.ContainsAny(c.Issuer, "#%\\") || path.Clean(issuer.Path) != issuer.Path || !strings.HasPrefix(issuer.Path, "/a/") || strings.TrimPrefix(issuer.Path, "/a/") == "" || strings.Contains(strings.TrimPrefix(issuer.Path, "/a/"), "/") || c.ClientID == "" || c.ClientSecret == "" {
		return nil, ErrConfig
	}
	redirect, e := url.Parse(c.RedirectURI)
	if e != nil || redirect.Scheme != "https" || redirect.Hostname() == "" || redirect.User != nil || strings.Contains(c.RedirectURI, "#") {
		return nil, ErrConfig
	}
	// Reuse the caller's trust configuration, never a browser cookie jar.
	// Token requests must not follow even same-host redirects.
	hc := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if supplied, _ := ctx.Value(oauth2.HTTPClient).(*http.Client); supplied != nil {
		hc.Transport = supplied.Transport
		if supplied.Timeout > 0 && supplied.Timeout < hc.Timeout {
			hc.Timeout = supplied.Timeout
		}
	}
	ctx = oidc.ClientContext(ctx, hc)
	provider, e := oidc.NewProvider(ctx, c.Issuer)
	if e != nil {
		return nil, ErrConfig
	}
	endpoint := provider.Endpoint()
	var metadata struct {
		Keys string `json:"jwks_uri"`
	}
	if provider.Claims(&metadata) != nil {
		return nil, ErrConfig
	}
	for _, raw := range []string{endpoint.AuthURL, endpoint.TokenURL, metadata.Keys} {
		u, e := url.Parse(raw)
		if e != nil || u.Scheme != "https" || u.Host != issuer.Host || u.User != nil || strings.ContainsAny(raw, "#%?\\") || path.Clean(u.Path) != u.Path || !strings.HasPrefix(u.Path, issuer.Path+"/") {
			return nil, ErrConfig
		}
	}
	endpoint.AuthStyle = oauth2.AuthStyleInHeader
	return &Client{httpClient: hc, pending: make(map[string]pending), issuer: c.Issuer, organization: c.OrganizationID,
		oauth:    oauth2.Config{Endpoint: endpoint, ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.RedirectURI, Scopes: []string{oidc.ScopeOpenID}},
		verifier: provider.Verifier(&oidc.Config{ClientID: c.ClientID, SupportedSigningAlgs: []string{"RS256"}})}, nil
}

// Begin returns an authorization URL and an independent browser-binding cookie.
// Set the cookie on the RP response and redirect to the returned URL.
func (c *Client) Begin() (string, *http.Cookie, error) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, p := range c.pending {
		if !p.expires.After(now) {
			delete(c.pending, key)
		}
	}
	if len(c.pending) >= 1024 {
		return "", nil, ErrBusy
	}
	key := rand.Text()
	p := pending{rand.Text(), rand.Text(), oauth2.GenerateVerifier(), now.Add(10 * time.Minute)}
	c.pending[key] = p
	return c.oauth.AuthCodeURL(p.state, oauth2.SetAuthURLParam("nonce", p.nonce), oauth2.S256ChallengeOption(p.verifier)), &http.Cookie{
		Name: CookieName, Value: key, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: 600}, nil
}

const CookieName = "__Host-authova-login"

// Finish consumes the browser binding once, including on a failed exchange.
// The caller owns the application session and must expire it by ExpiresAt.
func (c *Client) Finish(ctx context.Context, r *http.Request) (Identity, error) {
	return c.finish(ctx, r, nil)
}
func (c *Client) finish(ctx context.Context, r *http.Request, online *StatusCheck) (Identity, error) {
	cookies := r.CookiesNamed(CookieName)
	q, e := url.ParseQuery(r.URL.RawQuery)
	if e != nil || r.Method != http.MethodGet || len(cookies) != 1 || len(q["state"]) != 1 || len(q["code"]) != 1 || q.Get("code") == "" || q.Has("error") || (q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != c.issuer)) {
		return Identity{}, ErrLogin
	}
	key := cookies[0].Value
	c.mu.Lock()
	p, ok := c.pending[key]
	if ok && subtle.ConstantTimeCompare([]byte(p.state), []byte(q.Get("state"))) == 1 {
		delete(c.pending, key)
	} else {
		ok = false
	}
	c.mu.Unlock()
	if !ok || !p.expires.After(time.Now()) {
		return Identity{}, ErrLogin
	}
	ctx = oidc.ClientContext(ctx, c.httpClient)
	token, e := c.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(p.verifier))
	if e != nil || token.AccessToken == "" {
		return Identity{}, ErrLogin
	}
	raw, _ := token.Extra("id_token").(string)
	id, e := c.verifier.Verify(ctx, raw)
	if e != nil || id.Subject == "" || id.Issuer != c.issuer || len(id.Audience) != 1 || id.Nonce != p.nonce || id.IssuedAt.IsZero() || id.IssuedAt.After(time.Now().Add(time.Minute)) || !id.Expiry.After(id.IssuedAt) || id.VerifyAccessToken(token.AccessToken) != nil {
		return Identity{}, ErrLogin
	}
	var claims struct {
		AZP string `json:"azp"`
		Org struct {
			Version       int    `json:"version"`
			ID            string `json:"organization_id"`
			Member        string `json:"member_id"`
			Grant         string `json:"admission_id"`
			OrgVersion    int64  `json:"organization_version"`
			MemberVersion int64  `json:"member_version"`
			GrantVersion  int64  `json:"admission_version"`
		} `json:"authova_org"`
	}
	if id.Claims(&claims) != nil || (claims.AZP != "" && claims.AZP != c.oauth.ClientID) {
		return Identity{}, ErrLogin
	}
	o := claims.Org
	if c.organization != "" && (o.Version != 1 || o.ID != c.organization || o.Member == "" || o.Grant == "" || o.OrgVersion < 1 || o.MemberVersion < 1 || o.GrantVersion < 1) {
		return Identity{}, ErrLogin
	}
	if online != nil {
		*online = c.statusCheck(token.AccessToken, id.Expiry)
	}
	return Identity{c.issuer, id.Subject, o.ID, o.Member, id.Expiry}, nil
}
