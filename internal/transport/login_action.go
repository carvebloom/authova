package transport

import (
	"html/template"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

func (s *Server) loginAction(w http.ResponseWriter, r *http.Request, scope domain.Scope, parts []string, result application.LoginState, page loginPage, browserHandle string) {
	app, f, id := result.App, result.Flow, parts[1]
	var e error
	if r.Method != "POST" || len(parts) < 3 {
		problem(w, r, domain.ErrNotFound)
		return
	}
	if !s.validLoginPost(w, r, f) {
		return
	}
	action := parts[2]
	if meta := securityMeta(r); meta != nil {
		meta.ClientID = f.ClientID
		meta.SubjectRef = f.UserID
		meta.Action = "authentication.request"
		meta.Success = true
		switch action {
		case "appeal", "password", "challenges", "verify", "mfa", "recovery", "mfa-replace-confirm", "register", "reset", "organization-login", "complete", "enroll", "confirm":
			meta.Action = "authentication." + action
		}
	}
	if !s.limit(w, r, "flow-action:"+app.ID+":"+id+":"+remoteIP(r), 20, time.Minute) {
		return
	}
	if action == "passkey" {
		s.flowPasskey(w, r, app, scope, id, parts)
		return
	}
	switch action {
	case "appeal":
		s.loginAppeal(w, r, scope, result, page)
		return
	case "password":
		kind, value, normalErr := application.ParseIdentifier(r.PostForm.Get("kind"), r.PostForm.Get("identifier"))
		if normalErr != nil {
			problem(w, r, domain.ErrUnauthenticated)
			return
		}
		if !s.limit(w, r, "password-identifier:"+s.Service.Digest(app.ID, "attempt", value), 10, time.Minute) {
			return
		}
		if meta := securityMeta(r); meta != nil {
			meta.SubjectRef = s.Service.Digest(app.ID, "security-subject", value)
		}
		start := time.Now()
		e = s.Service.Authentication().PasswordLogin(r.Context(), scope, id, kind, value, r.Form.Get("password"))
		if s.Metrics != nil {
			s.Metrics.ObservePasswordLogin(time.Since(start), e)
		}
	case "challenges":
		kind := r.Form.Get("channel")
		value, normalErr := secure.Normalize(kind, r.Form.Get("destination"))
		if normalErr != nil {
			problem(w, r, domain.ErrInvalid)
			return
		}
		configured := s.EmailConfigured
		if kind == "phone" {
			configured = s.PhoneConfigured
		}
		page.ChallengeID, e = s.Service.Authentication().RequestChallenge(r.Context(), scope, id, r.Form.Get("purpose"), kind, value, configured)
	case "verify":
		e = s.Service.Authentication().VerifyChallenge(r.Context(), scope, id, r.Form.Get("challenge_id"), r.Form.Get("code"))
	case "bind":
		e = s.Service.SelfCare().BindVerifiedIdentifier(r.Context(), scope, id)
	case "register":
		e = s.Service.Authentication().Register(r.Context(), scope, id, r.Form.Get("password"), r.Form.Get("display_name"))
	case "reset":
		e = s.Service.Authentication().ResetPassword(r.Context(), scope, id, r.Form.Get("password"))
	case "mfa":
		if !s.limit(w, r, "mfa-user:"+app.ID+":"+f.UserID, 5, time.Minute) {
			return
		}
		e = s.Service.Authentication().VerifyMFA(r.Context(), scope, id, r.Form.Get("code"))
	case "enroll":
		page.Secret, e = s.Service.Authentication().EnrollMFA(r.Context(), scope, id)
	case "confirm":
		page.RecoveryCodes, e = s.Service.Authentication().ConfirmMFA(r.Context(), scope, id, r.Form.Get("code"))

	case "recovery":
		if !s.limit(w, r, "mfa-user:"+app.ID+":"+f.UserID, 5, time.Minute) {
			return
		}
		e = s.Service.Authentication().RecoveryMFA(r.Context(), scope, id, r.Form.Get("code"))
	case "mfa-replace-confirm":
		if !s.limit(w, r, "mfa-user:"+app.ID+":"+f.UserID, 5, time.Minute) {
			return
		}
		page.RecoveryCodes, e = s.Service.Authentication().ConfirmMFAReplacement(r.Context(), scope, id, r.Form.Get("code"))
	case "complete", "organization-login":
		r = r.WithContext(application.WithDevice(application.WithPeer(r.Context(), remoteIP(r)), r.UserAgent()))
		var handle string
		if code := strings.TrimSpace(r.PostForm.Get("invitation")); action == "complete" && code != "" {
			handle, e = s.Service.AcceptInvitation(r.Context(), scope, id, code)
		} else if action == "organization-login" {
			handle, e = s.Service.CompleteOrganizationLogin(r.Context(), scope, id, browserHandle, r.PostForm.Get("binding"))
		} else {
			handle, e = s.Service.Sessions().Complete(r.Context(), scope, id)
		}
		if e == nil {
			s.cookie(w, "av_session_"+app.Key, handle, "/a/"+app.Key, 30*24*3600)
			http.Redirect(w, r, "/a/"+app.Key+"/authorize/callback?id="+url.QueryEscape(id), http.StatusSeeOther)
			return
		}
	case "cancel":
		e = s.Service.Authentication().CancelLogin(r.Context(), scope, id)
	case "federation":
		s.federationStart(w, r, app, scope, id, r.Form.Get("connection_id"))
		return
	default:
		e = domain.ErrNotFound
	}
	s.renderLoginResult(w, r, scope, result, page, id, action, e)
}
func (s *Server) validLoginPost(w http.ResponseWriter, r *http.Request, f domain.Flow) bool {
	if !s.sameOrigin(r) {
		problem(w, r, domain.ErrForbidden)
		return false
	}
	if e := r.ParseForm(); e != nil {
		problem(w, r, domain.ErrInvalid)
		return false
	}
	csrf := r.Header.Get("X-CSRF-Token")
	if csrf == "" {
		csrf = r.Form.Get("_csrf")
	}
	if !secure.Equal(csrf, f.CSRF) || f.Completed {
		problem(w, r, domain.ErrForbidden)
		return false
	}
	return true
}

// Explicit kinds remain supported by existing clients. An address can start
// with a plus, so recognize a phone only when there is no email separator.
func (s *Server) loginAppeal(w http.ResponseWriter, r *http.Request, scope domain.Scope, result application.LoginState, page loginPage) {
	app, f := result.App, result.Flow
	if !page.Policy.PasswordLoginEnabled || f.Step != domain.StepChoose {
		problem(w, r, domain.ErrForbidden)
		return
	}
	if !s.limit(w, r, "review:"+app.ID+":"+remoteIP(r), 3, time.Minute) {
		return
	}
	input := r.PostForm.Get("identifier")
	if input == "" {
		input = r.PostForm.Get("email")
	}
	kind, normalized, err := application.ParseIdentifier("", input)
	if err != nil {
		problem(w, r, domain.ErrInvalid)
		return
	}
	if !s.limit(w, r, "password-identifier:"+s.Service.Digest(app.ID, "attempt", normalized), 10, time.Minute) {
		return
	}
	if err := s.Service.Accounts().RequestReview(r.Context(), scope, kind, normalized, r.PostForm.Get("password"), r.PostForm.Get("reason")); err != nil {
		problem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, `<!doctype html><html lang="zh"><meta charset="utf-8"><title>账号复核</title><p>如账号和凭据符合条件，复核申请已登记。请联系项目管理员跟进。</p><a href="`+template.HTMLEscapeString(page.Base)+`">返回登录</a></html>`)

}
