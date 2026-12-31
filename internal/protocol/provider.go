package protocol

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/diagnostic"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	jose "github.com/go-jose/go-jose/v4"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"
)

type Provider struct {
	cache          verificationCache
	service        *application.Service
	storage        *Storage
	engine         *op.Provider
	failureCount   atomic.Uint64
	lastFailureLog atomic.Int64
}

func New(s *application.Service) (*Provider, error) {
	st := &Storage{Service: s}
	config := &op.Config{CryptoKey: s.Vault.Derive("authorization-code"), CryptoKeyId: "v1", CodeMethodS256: true, GrantTypeRefreshToken: true, SupportedScopes: []string{"openid", "profile", "email", "phone", "offline_access"}}
	issuer := func(insecure bool) (op.IssuerFromRequest, error) {
		return func(r *http.Request) string { return req(r.Context()).App.Issuer }, nil
	}
	opts := []op.Option{op.WithCrypto(op.NewAES256GCMCrypto(config.CryptoKey, "v1"))}
	if s.Insecure {
		opts = append(opts, op.WithAllowInsecure())
	}
	engine, e := op.NewProvider(config, st, issuer, opts...)
	if e != nil {
		return nil, e
	}
	return &Provider{service: s, storage: st, engine: engine, cache: verificationCache{sets: map[string]verificationSet{}}}, nil
}
func failure(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": code})
}
func (p *Provider) ServeApp(w http.ResponseWriter, r *http.Request, app domain.App) {
	scope, e := domain.AppScope(app.ID)
	if e != nil {
		failure(w, 404, "invalid_request")
		return
	}
	prefix := "/a/" + app.Key
	relative := strings.TrimPrefix(r.URL.Path, prefix)
	if relative == "/.well-known/oauth-authorization-server" {
		relative = "/.well-known/openid-configuration"
		r = r.Clone(r.Context())
		r.URL.Path = prefix + relative
	}
	if p.browserCORS(w, r, app, relative) {
		return
	}
	route, ok := protocolRoute(relative)
	if !ok {
		failure(w, 404, "invalid_request")
		return
	}
	write := route.write
	if route.postOnly && r.Method != http.MethodPost {
		failure(w, 405, "invalid_request")
		return
	}
	if e = r.ParseForm(); e != nil {
		failure(w, 400, "invalid_request")
		return
	}
	caller := r.Form.Get("client_id")
	if basic, _, ok := r.BasicAuth(); ok {
		caller, _ = url.QueryUnescape(basic)
	}
	flowID := r.URL.Query().Get("id")
	cookie := ""
	if c, e := r.Cookie("av_flow_" + flowID); e == nil {
		cookie = c.Value
	}
	var record *httptest.ResponseRecorder
	serve := func(ctx context.Context) error {
		req(ctx).InstallationID = r.Form.Get("installation_id")
		req(ctx).Resource = r.Form.Get("resource")
		if len(r.Form["installation_id"]) > 1 || len(r.Form["resource"]) > 1 {
			record = httptest.NewRecorder()
			failure(record, 400, "invalid_request")
			return nil
		}
		record = httptest.NewRecorder()
		switch relative {
		case "/authorize":
			op.Authorize(record, r.WithContext(op.ContextWithIssuer(ctx, app.Issuer)), authorizeValidator{p.engine})
		case "/oauth/introspect":
			p.introspect(record, r.WithContext(ctx))
		case "/userinfo":
			p.userinfo(record, r.WithContext(ctx))
		case "/revoke":
			p.revoke(record, r.WithContext(ctx))
		default:
			http.StripPrefix(prefix, p.engine).ServeHTTP(record, r.WithContext(ctx))
		}
		if e := TransactionFailure(ctx); e != nil {
			return e
		}
		if record.Code >= 500 {
			return domain.ErrUnavailable
		}
		if relative == "/oauth/token" && record.Code == 200 {
			if e := p.profile(ctx, record); e != nil {
				return e
			}
		}
		if relative == "/.well-known/openid-configuration" && record.Code == 200 {
			p.discovery(app, record)
		}
		return nil
	}
	var err error
	if reader, ok := p.service.Store.(ports.IntrospectionReader); ok && relative == "/oauth/introspect" {
		ctx := WithTransaction(r.Context(), nil, app, caller, cookie)
		req(ctx).Introspection = reader
		err = serve(ctx)
	} else if reader, ok := p.service.Store.(ports.UserinfoReader); ok && relative == "/userinfo" {
		ctx := WithTransaction(r.Context(), nil, app, caller, cookie)
		req(ctx).Userinfo = reader
		err = serve(ctx)
	} else {
		run := func(t ports.AppTx) error {
			return serve(WithTransaction(r.Context(), t, app, caller, cookie))
		}
		if issuer, ok := p.service.Store.(ports.TokenExchanger); ok && relative == "/oauth/token" {
			err = issuer.TokenExchange(r.Context(), scope, run)
		} else {
			err = p.service.Store.App(r.Context(), scope, write, run)
		}
	}
	if err != nil {
		if errors.Is(err, domain.ErrRateLimit) {
			w.Header().Set("Retry-After", "1")
			failure(w, 429, "rate_limited")
			return
		}
		p.logTransactionFailure(r.Context(), relative, err)
		w.Header().Set("Retry-After", "1")
		failure(w, 503, "server_error")
		return
	}
	projectProtocolError(record)
	for key, values := range record.Header() {
		if key == "Content-Length" || strings.HasPrefix(strings.ToLower(key), "access-control-") {
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(record.Code)
	w.Write(record.Body.Bytes())
}

// Keep outage logs bounded while HTTP metrics retain every failed request.
// Audit facts are stored separately and are never sampled here.
func (p *Provider) logTransactionFailure(ctx context.Context, path string, err error) {
	p.failureCount.Add(1)
	now := time.Now().UnixNano()
	previous := p.lastFailureLog.Load()
	if now-previous >= int64(time.Second) && p.lastFailureLog.CompareAndSwap(previous, now) {
		diagnostic.Log(diagnostic.WithFailureCount(ctx, p.failureCount.Swap(0)), "protocol", "request", err)
	}
}
func (p *Provider) discovery(a domain.App, rec *httptest.ResponseRecorder) {
	var m map[string]any
	if json.Unmarshal(rec.Body.Bytes(), &m) != nil {
		return
	}
	m["grant_types_supported"] = []string{"authorization_code", "refresh_token", "client_credentials"}
	m["response_types_supported"] = []string{"code"}
	m["response_modes_supported"] = []string{"query"}
	m["token_endpoint_auth_methods_supported"] = []string{"none", "client_secret_basic"}
	m["code_challenge_methods_supported"] = []string{"S256"}
	delete(m, "device_authorization_endpoint")
	delete(m, "end_session_endpoint")
	m["scopes_supported"] = []string{"openid", "profile", "email", "phone", "offline_access"}
	rec.Body.Reset()
	json.NewEncoder(rec.Body).Encode(m)
}

// profile keeps the upstream code/PKCE engine but applies RFC 9068 typ/audience.
// Re-signing the ID token also updates at_hash to the final access token.
func (p *Provider) profile(ctx context.Context, rec *httptest.ResponseRecorder) error {
	var response map[string]json.RawMessage
	if e := json.Unmarshal(rec.Body.Bytes(), &response); e != nil {
		return e
	}
	var access, id string
	if e := json.Unmarshal(response["access_token"], &access); e != nil {
		return e
	}
	if rawID, exists := response["id_token"]; exists {
		if e := json.Unmarshal(rawID, &id); e != nil {
			return e
		}
		if id == "" {
			return domain.ErrUnavailable
		}
	}
	if access == "" {
		return domain.ErrUnavailable
	}
	k, e := p.storage.SigningKey(ctx)
	if e != nil {
		return e
	}
	at, e := jose.ParseSigned(access, []jose.SignatureAlgorithm{jose.RS256})
	if e != nil {
		return e
	}
	raw, e := at.Verify(&k.Key().(*rsa.PrivateKey).PublicKey)
	if e != nil {
		return e
	}
	var claims map[string]any
	if e = json.Unmarshal(raw, &claims); e != nil {
		return e
	}
	c, e := req(ctx).Tx.Client(req(ctx).ClientID)
	if e != nil {
		return e
	}
	idClaim, ok := claims["jti"].(string)
	if !ok || idClaim == "" {
		return domain.ErrUnavailable
	}
	issued := req(ctx).issued
	if issued == nil || issued.id != idClaim || issued.client == "" || issued.client != c.ClientID || issued.client != req(ctx).ClientID {
		return domain.ErrUnavailable
	}
	claims["aud"] = issued.audiences
	if issued.binding != nil {
		if issued.binding.TokenID != idClaim {
			return domain.ErrUnavailable
		}
		addAgentClaims(claims, *issued.binding)
	}
	signer, e := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: &jose.JSONWebKey{Key: k.Key(), KeyID: k.ID()}}, (&jose.SignerOptions{}).WithType("at+jwt"))
	if e != nil {
		return e
	}
	b, _ := json.Marshal(claims)
	signed, e := signer.Sign(b)
	if e != nil {
		return e
	}
	access, e = signed.CompactSerialize()
	if e != nil {
		return e
	}
	response["access_token"], _ = json.Marshal(access)
	if id != "" {
		j, e := jose.ParseSigned(id, []jose.SignatureAlgorithm{jose.RS256})
		if e != nil {
			return e
		}
		raw, e = j.Verify(&k.Key().(*rsa.PrivateKey).PublicKey)
		if e != nil {
			return e
		}
		var ic map[string]any
		if e = json.Unmarshal(raw, &ic); e != nil {
			return e
		}
		ic["aud"] = []string{c.ClientID}
		if proof := req(ctx).OrganizationAdmission; proof != nil {
			ic["authova_org"] = organizationClaim(*proof)
		}
		hash, e := oidc.ClaimHash(access, jose.RS256)
		if e != nil {
			return e
		}
		ic["at_hash"] = hash
		signer, e = jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: &jose.JSONWebKey{Key: k.Key(), KeyID: k.ID()}}, (&jose.SignerOptions{}).WithType("JWT"))
		if e != nil {
			return e
		}
		b, _ = json.Marshal(ic)
		signed, e = signer.Sign(b)
		if e != nil {
			return e
		}
		id, e = signed.CompactSerialize()
		if e != nil {
			return e
		}
		response["id_token"], _ = json.Marshal(id)
	}
	rec.Body.Reset()
	return json.NewEncoder(rec.Body).Encode(response)
}

// Human-readable upstream messages and parent/metadata are not a public trust boundary.
// Standard OAuth codes, status, redirect target and caller-bound state stay intact.
func projectProtocolError(rec *httptest.ResponseRecorder) {
	if location := rec.Header().Get("Location"); location != "" {
		if u, e := url.Parse(location); e == nil {
			q := u.Query()
			if q.Get("error") != "" {
				q.Set("error", publicOAuthCode(q.Get("error")))
				if q.Has("error_description") {
					q.Set("error_description", "The request could not be completed.")
				}
				q.Del("error_uri")
				u.RawQuery = q.Encode()
				rec.Header().Set("Location", u.String())
			}
		}
	}
	if rec.Code < 400 {
		return
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(rec.Body.Bytes(), &fields) != nil {
		return
	}
	var code string
	if json.Unmarshal(fields["error"], &code) != nil {
		return
	}
	out := map[string]string{"error": publicOAuthCode(code)}
	if _, ok := fields["error_description"]; ok {
		out["error_description"] = "The request could not be completed."
	}
	rec.Body.Reset()
	_ = json.NewEncoder(rec.Body).Encode(out)
}
func publicOAuthCode(code string) string {
	switch code {
	case "invalid_request", "invalid_client", "invalid_grant", "invalid_scope", "unauthorized_client", "unsupported_grant_type", "unsupported_response_type", "access_denied", "server_error", "temporarily_unavailable", "interaction_required", "login_required", "consent_required", "account_selection_required", "invalid_token", "insufficient_scope", "invalid_target", "rate_limited", "request_not_supported", "request_uri_not_supported", "registration_not_supported", "authorization_pending", "slow_down", "expired_token":
		return code
	}
	return "server_error"
}

// Only inserted into a newly verified/re-signed ID token in the issuance transaction.
func organizationClaim(p domain.OrganizationAdmission) map[string]any {
	return map[string]any{
		"version": 1, "organization_id": p.OrganizationID, "member_id": p.MemberID, "admission_id": p.AdmissionID,
		"organization_version": p.OrganizationVersion, "member_version": p.MemberVersion, "admission_version": p.AdmissionVersion,
	}
}

type routePolicy struct{ write, postOnly bool }

func protocolRoute(path string) (routePolicy, bool) {
	switch path {
	case "/.well-known/openid-configuration", "/keys", "/userinfo":
		return routePolicy{}, true
	case "/oauth/introspect":
		return routePolicy{postOnly: true}, true
	case "/oauth/token", "/revoke":
		return routePolicy{write: true, postOnly: true}, true
	case "/authorize", "/authorize/callback":
		return routePolicy{write: true}, true
	default:
		return routePolicy{}, false
	}
}
