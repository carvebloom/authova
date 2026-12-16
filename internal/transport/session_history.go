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

func (s *Server) sessionSettings(r *http.Request, t ports.AppTx, actor domain.Operator, write bool) (any, error) {
	var change *application.SessionPolicyChange
	if write {
		if r.Method != "POST" || len(r.URL.Query()) != 1 {
			return nil, domain.ErrInvalid
		}
		if !application.CanChangeSessions(actor) {
			return nil, domain.ErrForbidden
		}
		change = &application.SessionPolicyChange{}
		if decode(r, change) != nil {
			return nil, domain.ErrInvalid
		}
	}
	return s.Service.Sessions().Settings(t, actor, change)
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

func historyPage(t ports.AppTx, u domain.User, q url.Values, now time.Time) (any, error) {
	filter := q.Get("kind")
	if !slices.Contains([]string{"all", "auth", "success", "failed", "exit", "moderation"}, filter) {
		return nil, domain.ErrInvalid
	}
	days, err := strconv.Atoi(q.Get("days"))
	if err != nil || !slices.Contains([]int{1, 7, 30, 90}, days) {
		return nil, domain.ErrInvalid
	}
	since := application.DayStart(now).AddDate(0, 0, 1-days).Unix()
	before, id, err := pagePosition(q.Get("cursor"))
	if err != nil {
		return nil, err
	}
	items, err := t.UserEvents(u.ID, filter, since, before, id, 21)
	if err != nil {
		return nil, err
	}
	next := ""
	if len(items) > 20 {
		prev := items[19]
		next = strconv.FormatInt(prev.CreatedAt.Unix(), 10) + "." + prev.ID
		items = items[:20]
	}
	return map[string]any{"items": items, "next": next}, nil
}

func pagePosition(cursor string) (int64, string, error) {
	var before int64
	var id string
	var err error
	if cursor != "" {
		stamp, key, ok := strings.Cut(cursor, ".")
		before, err = strconv.ParseInt(stamp, 10, 64)
		if !ok || err != nil || before < 0 || len(key) != 36 || uuid.Validate(key) != nil {
			return 0, "", domain.ErrInvalid
		}
		id = key
	}
	return before, id, nil
}
