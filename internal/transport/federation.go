package transport

import (
	"html/template"
	"net/http"
	"net/url"
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/federation"
	"github.com/carvebloom/authova/internal/secure"
	"golang.org/x/oauth2"
)

func (s *Server) federationStart(w http.ResponseWriter, r *http.Request, app domain.App, scope domain.Scope, flow, connection string) {
	if meta := securityMeta(r); meta != nil {
		meta.Action = "authentication.federation_start"
		meta.Success = true
	}
	c, e := s.Service.Authentication().FederationConnection(r.Context(), scope, flow, connection)
	if e != nil {
		problem(w, r, e)
		return
	}
	if c.Status != "active" {
		problem(w, r, domain.ErrNotFound)
		return
	}
	upstream, e := federation.New(c.ProviderType, s.Service.UpstreamClient)
	if e != nil {
		problem(w, r, e)
		return
	}
	state := secure.Random(32)
	nonce := secure.Random(32)
	verifier := oauth2.GenerateVerifier()
	destination, e := upstream.Authorization(r.Context(), c, app.Issuer+"/ui/federation/callback", flow+"."+state, nonce, verifier)
	if e != nil {
		problem(w, r, e)
		return
	}
	e = s.Service.Authentication().BeginFederation(r.Context(), scope, flow, state, nonce, verifier, c)
	if e != nil {
		problem(w, r, e)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	federationNavigation.Execute(w, federationPresentation{App: app, URL: destination, AssetVersion: loginAssetVersion})

}
func (s *Server) federationCallback(w http.ResponseWriter, r *http.Request, app domain.App, scope domain.Scope) {
	if meta := securityMeta(r); meta != nil {
		meta.Action = "authentication.federation"
		meta.Success = true
	}
	parts := strings.SplitN(r.URL.Query().Get("state"), ".", 2)
	if len(parts) != 2 || len(parts[0]) != 43 {
		problem(w, r, domain.ErrForbidden)
		return
	}
	flow := parts[0]
	cookie, e := r.Cookie("av_flow_" + flow)
	if e != nil {
		problem(w, r, domain.ErrForbidden)
		return
	}
	subject, clientID, e := s.Service.Authentication().FinishFederation(r.Context(), scope, flow, cookie.Value, parts[1], func(c domain.Connection, nonce, verifier string) (federation.Identity, error) {
		if r.URL.Query().Get("error") != "" {
			return federation.Identity{}, domain.ErrUnauthenticated
		}
		upstream, e := federation.New(c.ProviderType, s.Service.UpstreamClient)
		if e != nil {
			return federation.Identity{}, e
		}
		code := r.URL.Query().Get("code")
		if c.ProviderType == "alipay" {
			query := r.URL.Query()
			if len(query["auth_code"]) != 1 || len(query["app_id"]) != 1 || query.Get("app_id") != c.ClientID || query.Has("code") {
				return federation.Identity{}, domain.ErrUnauthenticated
			}
			code = query.Get("auth_code")
		}
		return upstream.Authenticate(r.Context(), c, app.Issuer+"/ui/federation/callback", code, nonce, verifier)
	})
	if meta := securityMeta(r); meta != nil && subject != "" {
		meta.SubjectRef = subject
		meta.ClientID = clientID
	}
	if e != nil {
		problem(w, r, e)
		return
	}

	http.Redirect(w, r, app.Issuer+"/ui/flows/"+url.PathEscape(flow), http.StatusSeeOther)
}

var federationNavigation = template.Must(template.ParseFS(loginAssets, "assets/federation.html"))
