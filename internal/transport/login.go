package transport

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"

	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"

	"github.com/carvebloom/authova/internal/secure"
)

//go:embed assets/*.html assets/*.css assets/*.js
var loginAssets embed.FS
var loginTemplate = template.Must(template.ParseFS(loginAssets, "assets/login.html"))
var loginAssetVersion = func() string {
	hash := sha256.New()
	scripts, _ := fs.Glob(loginAssets, "assets/*.js")
	for _, path := range append([]string{"assets/login.css"}, scripts...) {
		data, err := loginAssets.ReadFile(path)
		if err != nil {
			panic(err) // Embedded asset inventory is verified when the binary is built.
		}
		hash.Write([]byte(path))
		hash.Write(data)
	}
	return hex.EncodeToString(hash.Sum(nil))[:16]
}()

type loginPage struct {
	AllSessions                           bool
	Team                                  bool
	OrganizationLogin                     application.OrganizationLogin
	ClientName, ClientID, ReturnOrigin    string
	Audiences                             []string
	EmailAvailable, PhoneAvailable        bool
	OTPRegistration                       bool
	OTPOnlyRegistration                   bool
	NeedsMFASetup                         bool
	PasskeyAvailable                      bool
	Policy                                domain.AuthenticationPolicy
	RecoveryCodes                         []string
	App                                   domain.App
	Flow                                  flowPresentation
	Connections                           []connectionPresentation
	ChallengeID, Error, Secret            string
	Scopes                                []string
	AgentName, AgentResource, AgentTenant string
	AgentGrantExpires                     string
	CSRF, Base                            string
}

func (loginPage) AssetVersion() string { return loginAssetVersion }

func normalizeQuery(kind, q string) (string, error) {
	v, e := secure.Normalize(kind, q)
	if e != nil {
		return "", domain.ErrInvalid
	}
	return v, nil
}
func maskUser(u *domain.User) {
	if u.Email != "" {
		u.Email = secure.Mask(u.Email)
	}
	if u.Phone != "" {
		u.Phone = secure.Mask(u.Phone)
	}
}
func (s *Server) cookie(w http.ResponseWriter, name, value, path string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: path, HttpOnly: true, Secure: !s.Service.Insecure, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
func (s *Server) sameOrigin(r *http.Request) bool { return r.Header.Get("Origin") == s.Service.BaseURL }
func (s *Server) loginUI(w http.ResponseWriter, r *http.Request, app domain.App) {
	scope, _ := domain.AppScope(app.ID)
	prefix := "/a/" + app.Key + "/ui/"
	relative := strings.TrimPrefix(r.URL.Path, prefix)
	if relative == "login-methods.js" && r.Method == "GET" {
		data, _ := loginAssets.ReadFile("assets/login-methods.js")
		w.Header().Set("Content-Type", "application/javascript")
		w.Write(data)
		return
	}
	if relative == "passkeys.js" && r.Method == "GET" {
		data, err := loginAssets.ReadFile("assets/passkeys.js")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/javascript")
		w.Write(data)
		return
	}
	if relative == "federation.js" && r.Method == "GET" {
		data, _ := loginAssets.ReadFile("assets/federation.js")
		w.Header().Set("Content-Type", "application/javascript")
		w.Write(data)
		return
	}
	if relative == "login.css" && r.Method == "GET" {
		b, _ := loginAssets.ReadFile("assets/login.css")
		w.Header().Set("Content-Type", "text/css")
		w.Header().Set("Cache-Control", "public,max-age=3600")
		w.Write(b)
		return
	}
	if strings.HasPrefix(relative, "account") {
		s.account(w, r, app, scope)
		return
	}
	if relative == "logout" {
		s.logout(w, r, app, scope)
		return
	}
	if relative == "federation/callback" {
		s.federationCallback(w, r, app, scope)
		return
	}
	parts := strings.Split(strings.Trim(relative, "/"), "/")
	if len(parts) < 2 || parts[0] != "flows" || len(parts[1]) != 43 {
		problem(w, r, domain.ErrNotFound)
		return
	}
	id := parts[1]
	var cookieValue, browserHandle string
	if c, e := r.Cookie("av_flow_" + id); e == nil {
		cookieValue = c.Value
	}
	if c, e := r.Cookie("av_session_" + app.Key); e == nil {
		browserHandle = c.Value
	}
	result, e := s.Service.Authentication().LoadLogin(r.Context(), scope, id, cookieValue, browserHandle, r.Method == "GET")

	if e != nil {
		problem(w, r, e)
		return
	}
	app = result.App
	f, systemClient := result.Flow, result.SystemClient
	if result.NewCookie != "" {
		s.cookie(w, "av_flow_"+id, result.NewCookie, "/a/"+app.Key, 600)
	}
	page := loginPage{NeedsMFASetup: result.NeedsMFASetup, App: app, Flow: flowPresentation{Step: f.Step}, Connections: presentConnections(result.Connections), ChallengeID: f.ChallengeID, CSRF: f.CSRF, Base: "/a/" + app.Key + "/ui/flows/" + id}
	page.Team = result.Team && result.Agent.ID == ""
	page.OrganizationLogin = result.Offer
	page.ClientName, page.ClientID = result.ClientName, f.ClientID
	page.EmailAvailable, page.PhoneAvailable = s.EmailConfigured, s.PhoneConfigured
	if result.Agent.ID != "" {
		page.AgentName = result.Agent.Name
		page.AgentResource = result.Installation.Resource
		page.AgentTenant = result.Installation.TenantID

	}
	page.Policy = app.AuthenticationPolicy()
	page.PasskeyAvailable = s.Service.Passkeys().PasskeyAvailable(app) && !systemClient
	if f.MFAOperation != "" {
		page.Secret = f.PendingTOTP
	}
	if systemClient {
		page.Policy.PasswordLoginEnabled = true
	}
	page.registrationOptions(f, systemClient)
	var request struct {
		AgentGrantExpires int64
		Scopes            []string
		RedirectURI       string
		Audiences         []string
	}
	if json.Unmarshal(f.Data, &request) == nil {
		page.Scopes = request.Scopes
		page.Audiences = request.Audiences
		if result.Agent.ID != "" {
			page.AgentGrantExpires = time.Unix(request.AgentGrantExpires, 0).UTC().Format(time.RFC3339)
		}
		redirect, err := url.Parse(request.RedirectURI)
		if err == nil && redirect.Host != "" && (redirect.Scheme == "https" || redirect.Scheme == "http") {
			page.ReturnOrigin = redirect.Scheme + "://" + redirect.Host
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data:; form-action 'self' "+redirect.Scheme+"://"+redirect.Host+"; frame-ancestors 'none'; base-uri 'none'")
		}
	}

	if r.Method == "GET" && len(parts) == 2 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		loginTemplate.Execute(w, page)
		return
	}
	s.loginAction(w, r, scope, parts, result, page, browserHandle)
}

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
		kind := r.Form.Get("kind")
		if kind == "" {
			kind = "email"
		}
		value, normalErr := secure.Normalize(kind, r.Form.Get("identifier"))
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
		e = s.Service.Authentication().PasswordLogin(r.Context(), scope, id, kind, value, r.Form.Get("password"))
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
func (s *Server) loginAppeal(w http.ResponseWriter, r *http.Request, scope domain.Scope, result application.LoginState, page loginPage) {
	app, f := result.App, result.Flow
	if !page.Policy.PasswordLoginEnabled || f.Step != domain.StepChoose {
		problem(w, r, domain.ErrForbidden)
		return
	}
	if !s.limit(w, r, "review:"+app.ID+":"+remoteIP(r), 3, time.Minute) {
		return
	}
	normalized, err := secure.Normalize("email", r.PostForm.Get("email"))
	if err != nil {
		problem(w, r, domain.ErrInvalid)
		return
	}
	if !s.limit(w, r, "password-identifier:"+s.Service.Digest(app.ID, "attempt", normalized), 10, time.Minute) {
		return
	}
	if err := s.Service.Accounts().RequestReview(r.Context(), scope, r.PostForm.Get("email"), r.PostForm.Get("password"), r.PostForm.Get("reason")); err != nil {
		problem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, `<!doctype html><html lang="zh"><meta charset="utf-8"><title>账号复核</title><p>如账号和凭据符合条件，复核申请已登记。请联系项目管理员跟进。</p><a href="`+template.HTMLEscapeString(page.Base)+`">返回登录</a></html>`)

}
func (s *Server) renderLoginResult(w http.ResponseWriter, r *http.Request, scope domain.Scope, result application.LoginState, page loginPage, id, action string, e error) {
	if meta := securityMeta(r); meta != nil {
		meta.Reason = securityFailure(e)
	}
	if errors.Is(e, domain.ErrUnavailable) || errors.Is(e, domain.ErrCommitUnknown) || errors.Is(e, domain.ErrRateLimit) {
		problem(w, r, e)
		return
	}
	if e != nil {
		page.Error = loginActionMessage(action, result.Flow.Step, e)
	}
	state, loadErr := s.Service.Authentication().ReloadLogin(r.Context(), scope, id)
	if loadErr == nil {
		current := state.Flow
		page.Flow = flowPresentation{Step: current.Step}
		page.CSRF = current.CSRF
		page.Policy = state.App.AuthenticationPolicy()
		page.ChallengeID = current.ChallengeID
		if result.SystemClient {
			page.Policy.PasswordLoginEnabled = true
		}
		page.registrationOptions(current, result.SystemClient)
		if current.Step == "mfa" && current.UserID != "" {
			page.NeedsMFASetup = state.NeedsMFASetup
		}
		if current.MFAOperation != "" {
			page.Secret = current.PendingTOTP
		}
	}
	if loadErr != nil {
		problem(w, r, loadErr)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if e != nil {
		w.WriteHeader(400)
	}
	loginTemplate.Execute(w, page)
}
func (s *Server) logout(w http.ResponseWriter, r *http.Request, app domain.App, scope domain.Scope) {
	c, e := r.Cookie("av_session_" + app.Key)
	if e != nil {
		problem(w, r, domain.ErrUnauthenticated)
		return
	}
	csrf := s.Service.Digest(app.ID, "logout-csrf", c.Value)
	if r.Method == "GET" {
		page := loginPage{App: app, Flow: flowPresentation{Step: "logout"}, Base: "/a/" + app.Key + "/ui/logout", CSRF: csrf}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		loginTemplate.Execute(w, page)
		return
	}
	if r.Method != "POST" || !s.sameOrigin(r) || r.ParseForm() != nil || !secure.Equal(csrf, r.Form.Get("_csrf")) {
		problem(w, r, domain.ErrForbidden)
		return
	}
	e = s.Service.Sessions().Logout(r.Context(), scope, c.Value, r.PostForm.Get("scope"))
	if e != nil {
		problem(w, r, e)
		return
	}
	s.cookie(w, "av_session_"+app.Key, "", "/a/"+app.Key, -1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	loginTemplate.Execute(w, loginPage{App: app, Flow: flowPresentation{Step: "signed_out"}, AllSessions: r.PostForm.Get("scope") == "all"})
}

// The rendered form follows the newly persisted flow after each POST, rather
// than the pre-action proof fields. No proof/contact values enter the template.
func (p *loginPage) registrationOptions(f domain.Flow, system bool) {
	if p.Flow.Step == domain.StepChoose {
		p.Policy.EmailOTPEnabled = p.Policy.EmailOTPEnabled && p.EmailAvailable
		p.Policy.PhoneOTPEnabled = p.Policy.PhoneOTPEnabled && p.PhoneAvailable
	}
	p.OTPRegistration = p.Policy.RegistrationEnabled && !p.Policy.PasswordLoginEnabled && !system && ((f.VerifiedKind == "email" && p.Policy.EmailOTPEnabled) || (f.VerifiedKind == "phone" && p.Policy.PhoneOTPEnabled))
	p.OTPOnlyRegistration = !p.Policy.PasswordLoginEnabled && !(p.Policy.PasskeyEnabled && p.PasskeyAvailable)
}

// Keep failures indistinguishable within a step. Never echo policy, user or grant details.
func loginActionMessage(action string, step domain.FlowStep, err error) string {
	if errors.Is(err, domain.ErrConflict) {
		return "登录状态已变化，请返回应用重新登录。"
	}
	switch action {
	case "organization-login":
		return "近期登录或项目权限已变化，请重新登录。"
	case "complete":
		if step == domain.StepConsent && errors.Is(err, domain.ErrForbidden) {
			return "未能授权登录。请确认选择了正确的账号，或联系管理员核对项目准入和登录策略，再从应用重新登录。"
		}
	case "password":
		return "登录未成功。请检查账号类型、账号和密码，或使用其他登录方式。"
	case "verify", "mfa":
		return "验证未通过。请检查验证码是否正确、是否仍在有效期内。"
	}
	return "无法完成操作，请检查输入或稍后重试。"
}
