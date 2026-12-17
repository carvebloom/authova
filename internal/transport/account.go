package transport

import (
	"html/template"
	"net/http"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

type accountConnection struct {
	connectionPresentation
	Bound int
}

var accountTemplate = template.Must(template.ParseFS(loginAssets, "assets/account.html"))

func (s *Server) account(w http.ResponseWriter, r *http.Request, a domain.App, scope domain.Scope) {
	cookie, e := r.Cookie("av_session_" + a.Key)
	if e != nil {
		problem(w, r, domain.ErrUnauthenticated)
		return
	}
	base := "/a/" + a.Key + "/ui/account"
	if r.URL.Path == base+"/team" {
		s.team(w, r, a, scope, cookie.Value)
		return
	}
	state, e := s.Service.Sessions().AccountOverview(r.Context(), scope, cookie.Value, r.Method == http.MethodGet && r.URL.Path == base)
	if e != nil {
		problem(w, r, e)
		return
	}
	session, user := state.Session, state.User
	var connections []accountConnection
	for _, c := range state.Connections {
		connections = append(connections, accountConnection{presentConnection(c), state.Bindings[c.ID]})
	}
	csrf := s.Service.Digest(a.ID, "account-csrf", cookie.Value)
	if s.accountAgents(w, r, a, scope, cookie.Value, csrf) {
		return
	}
	if s.accountPasskeys(w, r, a, scope, cookie.Value, csrf, user) {
		return
	}
	if r.Method == "GET" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		accountTemplate.Execute(w, accountPresentation{Team: state.Team, PasskeyEnabled: a.AuthenticationPolicy().PasskeyEnabled, PasskeyAvailable: s.Service.Passkeys().PasskeyAvailable(a), App: a, User: presentUser(user), Connections: connections, Base: base, CSRF: csrf, AssetVersion: loginAssetVersion})
		return
	}
	if r.Method != "POST" || !s.sameOrigin(r) || r.ParseForm() != nil || !secure.Equal(csrf, r.Form.Get("_csrf")) {
		problem(w, r, domain.ErrForbidden)
		return
	}
	if len(r.URL.Path) <= len(base) {
		w.WriteHeader(405)
		return
	}
	action := r.URL.Path[len(base)+1:]
	if meta := securityMeta(r); meta != nil {
		meta.Action = "account.security_change"
		meta.ClientID = session.ClientID
		meta.SubjectRef = user.ID
		meta.Success = true
	}
	switch action {
	case "mfa/replace":
		if !s.limit(w, r, "mfa-user:"+a.ID+":"+user.ID, 5, time.Minute) {
			return
		}
		handle := secure.Random(32)
		flow, err := s.Service.Authentication().BeginMFAReplacement(r.Context(), scope, cookie.Value, r.Form.Get("code"), handle)
		if err != nil {
			problem(w, r, err)
			return
		}
		s.cookie(w, "av_flow_"+flow.ID, handle, "/a/"+a.Key, 600)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		loginTemplate.Execute(w, loginPage{App: a, Flow: flowPresentation{Step: flow.Step}, Secret: flow.PendingTOTP, CSRF: flow.CSRF, Base: "/a/" + a.Key + "/ui/flows/" + flow.ID})
		return
	case "mfa/recovery-codes":
		if !s.limit(w, r, "mfa-user:"+a.ID+":"+user.ID, 5, time.Minute) {
			return
		}
		codes, err := s.Service.Authentication().RegenerateRecoveryCodes(r.Context(), scope, cookie.Value, r.Form.Get("code"))
		if err != nil {
			problem(w, r, err)
			return
		}
		s.cookie(w, "av_session_"+a.Key, "", "/a/"+a.Key, -1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		loginTemplate.Execute(w, loginPage{App: a, RecoveryCodes: codes, Flow: flowPresentation{Step: domain.StepMFAMaintenanceComplete}})
		return
	case "password":
		if !s.limit(w, r, "password-user:"+a.ID+":"+user.ID, 5, time.Minute) ||
			!s.limit(w, r, "password-source:"+a.ID+":"+remoteIP(r), 20, time.Minute) {
			return
		}
		e = s.Service.SelfCare().SelfPassword(r.Context(), scope, cookie.Value, r.Form.Get("old_password"), r.Form.Get("new_password"))
	case "erase":
		if r.Form.Get("confirm") != "DELETE" {
			e = domain.ErrInvalid
		} else {
			e = s.Service.SelfCare().EraseSelf(r.Context(), scope, cookie.Value)
		}
	case "identifier", "link":
		flow, handle, err := s.Service.Sessions().BeginAccountFlow(r.Context(), scope, session, user, action == "link")
		e = err
		if e != nil {
			break
		}
		s.cookie(w, "av_flow_"+flow.ID, handle, "/a/"+a.Key, 600)
		if action == "link" {
			s.federationStart(w, r, a, scope, flow.ID, r.Form.Get("connection_id"))
			return
		}
		if !s.limit(w, r, "account-identifier:"+a.ID+":"+user.ID, 5, time.Hour) {
			return
		}
		kind := r.Form.Get("kind")
		configured := s.EmailConfigured
		if kind == "phone" {
			configured = s.PhoneConfigured
		}
		_, e = s.Service.Authentication().RequestChallenge(r.Context(), scope, flow.ID, "change_identifier", kind, r.Form.Get("destination"), configured)
		if e == nil {
			http.Redirect(w, r, a.Issuer+"/ui/flows/"+flow.ID, http.StatusSeeOther)
			return
		}
	case "unlink":
		if session.AuthTime < s.Service.Now().Add(-10*time.Minute).Unix() {
			e = domain.ErrUnauthenticated
			break
		}
		e = s.Service.SelfCare().UnlinkExternal(r.Context(), scope, cookie.Value, r.Form.Get("connection_id"), s.EmailConfigured, s.PhoneConfigured)

	default:
		e = domain.ErrNotFound
	}
	if e != nil {
		problem(w, r, e)
		return
	}
	s.cookie(w, "av_session_"+a.Key, "", "/a/"+a.Key, -1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	loginTemplate.Execute(w, loginPage{App: a, Flow: flowPresentation{Step: "signed_out"}})
}
