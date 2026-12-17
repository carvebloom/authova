package transport

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

var agentAccountTemplate = template.Must(template.ParseFS(loginAssets, "assets/agents.html"))

type accountAgentGrant struct {
	Grant     domain.AgentGrant
	Name      string
	Live      bool
	ExpiresAt string
}
type accountAgentPage struct {
	App                            domain.App
	Items                          []accountAgentGrant
	Next, Base, CSRF, AssetVersion string
}

func (s *Server) accountAgents(w http.ResponseWriter, r *http.Request, a domain.App, scope domain.Scope, handle, csrf string) bool {
	base := "/a/" + a.Key + "/ui/account/agents"
	if r.URL.Path != base && !strings.HasPrefix(r.URL.Path, base+"/") {
		return false
	}
	if r.Method != "GET" && r.Method != "POST" {
		w.WriteHeader(405)
		return true
	}
	if r.Method == "POST" && (!s.sameOrigin(r) || r.ParseForm() != nil || !secure.Equal(csrf, r.Form.Get("_csrf"))) {
		problem(w, r, domain.ErrForbidden)
		return true
	}
	sessions := s.Service.Sessions()
	if r.Method == "POST" {
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, base+"/"), "/")
		version, err := strconv.ParseInt(r.Form.Get("config_version"), 10, 64)
		switch {
		case r.Form.Get("confirm") != "revoke":
			problem(w, r, domain.ErrInvalid)
		case len(parts) != 2 || parts[1] != "revoke":
			problem(w, r, domain.ErrNotFound)
		case err != nil:
			problem(w, r, domain.ErrInvalid)
		default:
			if err = sessions.RevokeAccountGrant(r.Context(), scope, handle, parts[0], version); err != nil {
				problem(w, r, err)
				return true
			}
			http.Redirect(w, r, base, http.StatusSeeOther)
		}
		return true
	}
	after, limit := paging(r)
	grants, err := sessions.AccountAgentGrants(r.Context(), scope, handle, after, limit)
	if err != nil {
		problem(w, r, err)
		return true
	}
	page := accountAgentPage{App: a, Base: base, CSRF: csrf, AssetVersion: loginAssetVersion, Next: grants.Next, Items: make([]accountAgentGrant, 0, len(grants.Items))}
	for _, item := range grants.Items {
		page.Items = append(page.Items, accountAgentGrant{Grant: item.Grant, Name: item.Name, Live: item.Live, ExpiresAt: time.Unix(item.Grant.Expires, 0).UTC().Format(time.RFC3339)})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	agentAccountTemplate.Execute(w, page)
	return true
}
