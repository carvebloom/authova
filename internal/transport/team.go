package transport

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

var teamTemplate = template.Must(template.ParseFS(loginAssets, "assets/team.html"))

type teamPage struct {
	application.ProjectRoster
	Base, CSRF, AssetVersion, Message string
	Email                             bool
}

func (s *Server) team(w http.ResponseWriter, r *http.Request, a domain.App, scope domain.Scope, handle string) {
	base := "/a/" + a.Key + "/ui/account/team"
	csrf := s.Service.Digest(a.ID, "team-csrf", handle)
	if r.Method == http.MethodGet {
		after := r.URL.Query().Get("after")
		if len(after) > 64 {
			problem(w, r, domain.ErrInvalid)
			return
		}
		roster, e := s.Service.ProjectRoster(r.Context(), scope, handle, after)
		if e != nil {
			problem(w, r, e)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		teamTemplate.Execute(w, teamPage{ProjectRoster: roster, Base: base, CSRF: csrf, AssetVersion: loginAssetVersion, Email: s.EmailConfigured})
		return
	}
	if r.Method != http.MethodPost || !s.sameOrigin(r) || r.ParseForm() != nil || !secure.Equal(r.PostForm.Get("_csrf"), csrf) {
		problem(w, r, domain.ErrForbidden)
		return
	}
	if !s.limit(w, r, "team:"+a.ID+":"+csrf, 15, time.Minute) {
		return
	}
	form := r.PostForm
	var err error
	var message string
	switch form.Get("action") {
	case "invite", "cancel":
		cancel := form.Get("action") == "cancel"
		if !cancel && !s.EmailConfigured {
			problem(w, r, domain.ErrUnavailable)
			return
		}
		err = s.Service.InviteMember(r.Context(), scope, handle, form.Get("email"), cancel)
		message = "邀请已进入邮件队列。请对方从当前项目发起登录或注册，在确认授权时填写邀请码。"
		if cancel {
			message = "邀请已撤回。"
		}
	case "access":
		mv, e1 := strconv.ParseInt(form.Get("member_version"), 10, 64)
		gv, e2 := strconv.ParseInt(form.Get("grant_version"), 10, 64)
		if e1 != nil || e2 != nil || mv < 1 || gv < 0 {
			problem(w, r, domain.ErrInvalid)
			return
		}
		err = s.Service.ChangeProjectAccess(r.Context(), scope, handle, form.Get("user"), form.Get("status"), strings.TrimSpace(form.Get("reason")), mv, gv)
		message = "项目准入已更新。已有业务会话请在项目内另行管理。"
	default:
		err = domain.ErrInvalid
	}
	if err != nil {
		problem(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	teamTemplate.Execute(w, teamPage{Base: base, Message: message, AssetVersion: loginAssetVersion})
}
