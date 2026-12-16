package transport

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/google/uuid"
)

func sessionSettings(r *http.Request, t ports.AppTx, actor domain.Operator, write bool) (any, error) {
	a, err := t.App()
	if err != nil {
		return nil, err
	}
	if write {
		if r.Method != "POST" || len(r.URL.Query()) != 1 {
			return nil, domain.ErrInvalid
		}
		if actor.Role != "owner" && (actor.AppID != "" || actor.Role != "admin") {
			return nil, domain.ErrForbidden
		}
		var c struct {
			Version  int64  `json:"version"`
			Limit    *int   `json:"limit"`
			Hours    int    `json:"hours"`
			Overflow string `json:"overflow"`
			Reason   string `json:"reason"`
		}
		if decode(r, &c) != nil || c.Limit == nil || !application.ValidReason(c.Reason) {
			return nil, domain.ErrInvalid
		}
		p := domain.SessionPolicy{Limit: *c.Limit, Hours: c.Hours, Overflow: c.Overflow}
		if !p.Valid() {
			return nil, domain.ErrInvalid
		}
		if c.Version != a.Version {
			return nil, domain.ErrConflict
		}
		a.SessionPolicy = p
		a.Version++
		if err = t.UpdateAppConfig(a); err != nil {
			return nil, err
		}
		if err = t.Audit(event(a.ID, actor.ID, "app.session_policy_update", a.ID, c.Reason)); err != nil {
			return nil, err
		}
	}
	return map[string]any{"version": a.Version, "policy": a.EffectiveSessions()}, nil
}

func deviceInfo(s domain.Session, u domain.User, now time.Time) map[string]any {
	state := s.Status
	if state == "active" {
		switch {
		case s.Epoch != u.Epoch || u.Status != "active":
			state = "revoked"
		case !s.ExpiresAt.After(now):
			state = "expired"
		}
	}
	row := map[string]any{"id": s.ID, "device": s.Device, "created": s.CreatedAt, "expires": s.ExpiresAt, "methods": s.AMR, "valid": state == "active", "status": state, "network": s.Network, "client": s.ClientID}
	if !s.LastGrant.IsZero() {
		row["last_grant"] = s.LastGrant
	}
	if !s.Ended.IsZero() {
		row["ended"] = s.Ended
	}
	return row
}
func devicePage(t ports.AppTx, u domain.User, before string, now time.Time) (any, error) {
	if before != "" && uuid.Validate(before) != nil {
		return nil, domain.ErrInvalid
	}
	rows, err := t.DeviceSessions(u.ID, before, 21)
	if err != nil {
		return nil, err
	}
	items := []map[string]any{}
	for _, s := range rows[:min(len(rows), 20)] {
		items = append(items, deviceInfo(s, u, now))
	}
	next := ""
	if len(rows) > 20 {
		next = rows[19].ID
	}
	return map[string]any{"items": items, "next": next}, nil
}

var authEvents = []string{"session.create", "login.password_failed", "session.logout", "session.logout_all", "session.revoke", "session.limit", "user.signout"}

func historyPage(t ports.AppTx, u domain.User, q url.Values, now time.Time) (any, error) {
	filter := q.Get("kind")
	if !slices.Contains([]string{"all", "auth", "success", "failed", "exit", "moderation"}, filter) {
		return nil, domain.ErrInvalid
	}
	days, err := strconv.Atoi(q.Get("days"))
	if err != nil || !slices.Contains([]int{1, 7, 30, 90}, days) {
		return nil, domain.ErrInvalid
	}
	since := dayStart(now).AddDate(0, 0, 1-days).Unix()
	var before int64
	var id string
	if cursor := q.Get("cursor"); cursor != "" {
		stamp, key, ok := strings.Cut(cursor, ".")
		before, err = strconv.ParseInt(stamp, 10, 64)
		if !ok || err != nil || before < 0 || len(key) != 36 || uuid.Validate(key) != nil {
			return nil, domain.ErrInvalid
		}
		id = key
	}
	// Actor and subject are encrypted. Bound the per-request scan even for
	// sparse accounts, returning a continuation on empty windows too.
	const window = 512
	rows, err := t.AuditWindow(since, before, id, window+1)
	if err != nil {
		return nil, err
	}
	items := []domain.Audit{}
	next := ""
	for i, a := range rows {
		if i == window || len(items) == 20 {
			prev := rows[i-1]
			next = strconv.FormatInt(prev.CreatedAt.Unix(), 10) + "." + prev.ID
			break
		}
		if a.ActorID != u.ID && a.SubjectID != u.ID && a.RelatedUser != u.ID {
			continue
		}
		match := false
		switch filter {
		case "auth":
			match = slices.Contains(authEvents, a.Action)
		case "success":
			match = a.Action == "session.create"
		case "failed":
			match = a.Action == "login.password_failed"
		case "exit":
			match = slices.Contains(authEvents[2:], a.Action)
		case "moderation":
			match = slices.Contains([]string{"user.enable", "user.disable", "user.appeal", "user.reject_appeal"}, a.Action)
		case "all":
			match = true
		}
		if match {
			items = append(items, a)
		}
	}
	return map[string]any{"items": items, "next": next}, nil
}
