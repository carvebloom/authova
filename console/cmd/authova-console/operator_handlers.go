package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	sdk "github.com/carvebloom/authova/console/internal/coreapi"
	"github.com/carvebloom/authova/console/internal/diagnostic"
)

func (b *bff) login(w http.ResponseWriter, r *http.Request) {

	var in struct{ Email, Password, TOTP string }
	if decodeJSON(r, &in) != nil {
		problem(w, 400, "invalid_request")
		return
	}
	login, e := b.api.Login(r.Context(), in.Email, in.Password, in.TOTP)
	if e != nil {
		var p *sdk.Problem
		if errors.As(e, &p) {
			if p.Status >= 500 {
				diagnostic.Log(diagnostic.WithUpstream(r.Context(), p.RequestID), "console", "upstream", diagnostic.Wrap(e, "console", "upstream"))
			}
			if p.RequestID != "" {
				w.Header().Set("X-Request-ID", diagnostic.ID(p.RequestID))
			}
			response(w, p.Status, p)
		} else {
			diagnostic.Log(r.Context(), "console", "upstream", e)
			problem(w, 503, "dependency_unavailable")
		}
		return
	}
	s := session{Token: login.Token, CSRF: random(), Operator: login.Operator, Expires: login.ExpiresAt}
	raw, _ := json.Marshal(s)
	encrypted, e := b.crypt(raw, true)
	if e != nil {
		diagnostic.Log(r.Context(), "console", "upstream", e)
		problem(w, 503, "dependency_unavailable")
		return
	}
	id := random()
	if e = b.cache.Do(r.Context(), b.cache.B().Set().Key("authova:console:"+id).Value(string(encrypted)).ExSeconds(int64(time.Until(s.Expires).Seconds())).Build()).Error(); e != nil {
		diagnostic.Log(r.Context(), "console", "query", diagnostic.Wrap(e, "console", "query"))
		problem(w, 503, "dependency_unavailable")
		return
	}
	b.cookie(w, id, 8*3600)
	response(w, 200, map[string]any{"operator": s.Operator, "csrf_token": s.CSRF})
	return
}

func (b *bff) currentOperator(w http.ResponseWriter, r *http.Request, s session, id string) {

	resp, e := b.api.Request(r.Context(), "GET", "/api/v1/platform/me", s.Token, "", nil)
	if e != nil {
		diagnostic.Log(r.Context(), "console", "upstream", e)
		problem(w, 503, "dependency_unavailable")
		return
	}
	if resp.Status != 200 {
		if resp.Status == http.StatusUnauthorized {
			// Authoritative rejection also invalidates the BFF copy so a page
			// reload cannot restore a session that requires fresh authentication.
			_ = b.invalidateRejectedSession(r.Context(), id, s)
		}
		w.Header().Set("Content-Type", "application/problem+json")
		if resp.RequestID != "" {
			w.Header().Set("X-Request-ID", diagnostic.ID(resp.RequestID))
		}
		if resp.Status >= 500 {
			diagnostic.Log(diagnostic.WithUpstream(r.Context(), resp.RequestID), "console", "upstream", diagnostic.Wrap(errors.New("upstream unavailable"), "console", "upstream"))
		}
		w.WriteHeader(resp.Status)
		_ = json.NewEncoder(w).Encode(sdk.ProjectProblem(resp.Status, resp.Body, resp.RequestID))
		return
	}
	var current struct {
		Operator sdk.Operator `json:"operator"`
	}
	if decodeErr := json.Unmarshal(resp.Body, &current); decodeErr != nil {
		diagnostic.Log(diagnostic.WithUpstream(r.Context(), resp.RequestID), "console", "decode", diagnostic.Wrap(decodeErr, "console", "decode"))
		problem(w, 503, "invalid_response")
		return
	}
	response(w, 200, map[string]any{"operator": current.Operator, "csrf_token": s.CSRF})
	return
}

func (b *bff) logout(w http.ResponseWriter, r *http.Request, s session, id string) {
	var e error
	var resp sdk.Response
	if s.AppKey != "" {
		e = b.revokeAppSession(r.Context(), s)
		resp.Status = 204
	} else {
		resp, e = b.api.Request(r.Context(), "DELETE", "/api/v1/platform/sessions", s.Token, "", nil)
	}
	if e != nil || resp.Status != 204 {
		diagnostic.Log(diagnostic.WithUpstream(r.Context(), resp.RequestID), "console", "upstream", e)
		problem(w, 503, "logout_failed")
		return
	}
	if e = b.cache.Do(r.Context(), b.cache.B().Del().Key("authova:console:"+id).Build()).Error(); e != nil {
		diagnostic.Log(r.Context(), "console", "cleanup", diagnostic.Combine(nil, e, true))
		problem(w, 503, "logout_failed")
		return
	}
	b.cookie(w, "", -1)
	w.WriteHeader(204)
	return
}
