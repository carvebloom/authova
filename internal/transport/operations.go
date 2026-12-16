package transport

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Console-only read models. No raw user, session or credential is serialized.
type dayStats struct {
	Date     string `json:"date"`
	New      int    `json:"new"`
	Active   int    `json:"active"`
	Logins   int    `json:"logins"`
	Verified int    `json:"verified"`
	Failed   int    `json:"failed"`
}
type report struct {
	Days     []dayStats     `json:"days"`
	Total    int            `json:"total"`
	Disabled int            `json:"disabled"`
	MFA      int            `json:"mfa"`
	Active   int            `json:"active"`
	Flagged  int            `json:"flagged"`
	Appeals  int            `json:"appeals"`
	Sessions int            `json:"sessions"`
	DAU      int            `json:"dau"`
	WAU      int            `json:"wau"`
	MAU      int            `json:"mau"`
	Channels map[string]int `json:"channels"`
	Alerts   int            `json:"alerts"`
	Recent   []string       `json:"recent"`
}

const auditLimit = 20000

var reportingZone = time.FixedZone("UTC+8", 8*3600)

func dayStart(now time.Time) time.Time {
	y, m, d := now.In(reportingZone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, reportingZone)
}
func dashboard(t ports.AppTx, now time.Time, days int) (report, error) {
	out := report{Channels: map[string]int{}, Recent: []string{}}
	if days != 7 && days != 30 && days != 90 {
		return out, domain.ErrInvalid
	}
	today := dayStart(now)
	first := today.AddDate(0, 0, 1-days)
	for i := 0; i < days; i++ {
		out.Days = append(out.Days, dayStats{Date: first.AddDate(0, 0, i).Format(time.DateOnly)})
	}
	// Bound per-request work. Refuse partial statistics instead of presenting a
	// truncated scan as an exact count. Never combine subjects across issuers.
	cursor := ""
	for {
		users, e := t.Users(cursor, 250)
		if e != nil {
			return out, e
		}
		if out.Total+len(users) > 10000 {
			return out, domain.ErrUnavailable
		}
		for _, u := range users {
			cursor = u.ID
			out.Total++
			if u.Status == "active" {
				out.Active++
				if u.TOTPSecret != "" {
					out.MFA++
				}
			}
			if u.Status == "disabled" {
				out.Disabled++
			}
			if u.Risk {
				out.Flagged++
			}
			if u.Appeal != "" {
				out.Appeals++
			}
			ch := u.Channel
			if ch == "" {
				ch = "unknown"
			}
			out.Channels[ch]++
			if !u.CreatedAt.Before(first) && !u.CreatedAt.After(now) {
				out.Days[int(u.CreatedAt.Sub(first)/(24*time.Hour))].New++
			}
		}
		if len(users) < 250 {
			break
		}
	}
	var e error
	out.Sessions, e = t.LiveSessionCount(now.Unix())
	if e != nil {
		return out, e
	}
	events, e := t.RecentAudits(today.AddDate(0, 0, 1-max(days, 30)).Unix(), auditLimit+1)
	if e != nil {
		return out, e
	}
	if len(events) > auditLimit {
		return out, domain.ErrUnavailable
	}
	seen := map[struct {
		day int
		id  string
	}]bool{}
	week, month, failed := map[string]bool{}, map[string]bool{}, map[string]int{}
	for _, a := range events {
		if a.CreatedAt.After(now) {
			continue
		}
		if len(out.Recent) < 6 && !a.CreatedAt.Before(first) {
			out.Recent = append(out.Recent, a.CreatedAt.In(reportingZone).Format("2006-01-02 15:04")+" "+a.Action)
		}
		if a.Action == "session.create" && a.ActorID != "" {
			if !a.CreatedAt.Before(today.AddDate(0, 0, -6)) {
				week[a.ActorID] = true
			}
			if !a.CreatedAt.Before(today.AddDate(0, 0, -29)) {
				month[a.ActorID] = true
			}
		}
		if a.CreatedAt.Before(first) {
			continue
		}
		i := int(a.CreatedAt.Sub(first) / (24 * time.Hour))
		switch a.Action {
		case "session.create":
			out.Days[i].Logins++
			k := struct {
				day int
				id  string
			}{i, a.ActorID}
			if a.ActorID != "" && !seen[k] {
				out.Days[i].Active++
				seen[k] = true
			}
		case "login.password_ok":
			out.Days[i].Verified++
		case "login.password_failed":
			out.Days[i].Failed++
			if a.ActorID != "" && !a.CreatedAt.Before(today) {
				failed[a.ActorID]++
			}
		}
	}
	for _, n := range failed {
		if n >= 5 {
			out.Alerts++
		}
	}
	out.DAU, out.WAU, out.MAU = out.Days[days-1].Active, len(week), len(month)
	return out, nil
}

func operationRow(u domain.User) map[string]any {
	return map[string]any{"id": u.ID, "name": u.DisplayName, "epoch": u.Epoch, "revision": u.ReviewVersion, "created": u.CreatedAt, "status": u.Status, "until": u.BanUntil, "flag": u.Risk, "appeal": u.Appeal != "", "reset": u.ResetRequired, "mfa": u.TOTPSecret != "", "password": u.PasswordHash != ""}
}
func userRecord(t ports.AppTx, u domain.User, now time.Time) (any, error) {
	out := operationRow(u)
	out["appeal_text"] = u.Appeal
	sessions, e := t.DeviceSessions(u.ID, "", 101)
	if e != nil {
		return nil, e
	}
	history := []map[string]any{}
	for _, s := range sessions[:min(100, len(sessions))] {
		history = append(history, deviceInfo(s, u, now))
	}
	out["devices"] = history
	active := 0
	if u.Status == "active" {
		active, e = t.ActiveForUser(u.ID, u.Epoch, now.Unix())
		if e != nil {
			return nil, e
		}
	}
	out["active_count"] = active
	recent := 0
	for _, s := range sessions {
		if !s.CreatedAt.Before(now.Add(-10 * time.Minute)) {
			recent++
		}
	}
	out["burst"] = recent >= 3
	out["changed_device"] = len(sessions) > 1 && sessions[0].Device != "" && sessions[1].Device != "" && sessions[0].Device != sessions[1].Device
	out["changed_network"] = len(sessions) > 1 && sessions[0].Network != "" && sessions[1].Network != "" && sessions[0].Network != sessions[1].Network
	out["more_devices"] = len(sessions) > 100
	events, e := t.RecentAudits(dayStart(now).AddDate(0, 0, -89).Unix(), auditLimit+1)
	if e != nil {
		return nil, e
	}
	trail := []domain.Audit{}
	out["more_events"] = len(events) > auditLimit
	failures := 0
	for _, event := range events {
		if event.ActorID != u.ID && event.SubjectID != u.ID && event.RelatedUser != u.ID {
			continue
		}
		if event.Action == "login.password_failed" && !event.CreatedAt.Before(dayStart(now)) {
			failures++
		}
		if event.Action == "session.create" && out["last"] == nil {
			out["last"] = event.CreatedAt
		}
		if len(trail) >= 100 {
			out["more_events"] = true
			continue
		}
		trail = append(trail, event)
	}
	out["events"] = trail
	out["failures"] = failures
	m, e := t.OrganizationMember(u.ID)
	if e == nil {
		out["member"] = map[string]string{"organization": m.OrganizationID, "role": m.Role, "status": m.Status}
		clients, err := t.Clients("", 101)
		if err != nil {
			return nil, err
		}
		projects := []map[string]string{}
		for _, c := range clients[:min(len(clients), 100)] {
			if c.System {
				continue
			}
			g, err := t.OrganizationAdmission(m.ID, c.ClientID)
			if errors.Is(err, domain.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			projects = append(projects, map[string]string{"name": c.Name, "id": c.ClientID, "status": g.Status})
		}
		out["projects"] = projects
		out["more_projects"] = len(clients) > 100
	} else if !errors.Is(e, domain.ErrNotFound) {
		return nil, e
	}
	return out, nil
}
func (s *Server) operations(w http.ResponseWriter, r *http.Request, call *managementCall) {
	var output any
	q := r.URL.Query()
	mode := q.Get("view")
	err := s.Service.AppManage(call.ctx, bearer(r), call.scope, call.write, true, func(t ports.AppTx, actor domain.Operator) error {
		now := s.Service.Now()
		if mode == "sessions" {
			var err error
			output, err = sessionSettings(r, t, actor, call.write)
			return err
		}
		if call.write {
			if r.Method != "POST" || len(q) > 0 {
				return domain.ErrInvalid
			}
			var c application.UserCommand
			if e := decode(r, &c); e != nil {
				return e
			}
			if e := s.Service.ApplyUsers(t, actor, call.scope.ID(), c); e != nil {
				return e
			}
			output = map[string]int{"changed": len(c.Targets)}
			return nil
		}
		var e error
		switch mode {
		case "summary":
			n, _ := strconv.Atoi(q.Get("days"))
			output, e = dashboard(t, now, n)
		case "devices", "history":
			u, err := t.User(q.Get("user"), false)
			if err != nil {
				return err
			}
			if mode == "devices" {
				output, e = devicePage(t, u, q.Get("cursor"), now)
			} else {
				output, e = historyPage(t, u, q, now)
			}
		case "detail":
			u, err := t.User(q.Get("user"), false)
			if err != nil {
				return err
			}
			output, e = userRecord(t, u, now)
		case "users":
			status := q.Get("status")
			if !slices.Contains([]string{"", "active", "disabled", "deleted", "quarantined"}, status) {
				return domain.ErrInvalid
			}
			var dates [2]int64
			for i, key := range []string{"from", "to"} {
				if v := q.Get(key); v != "" {
					d, err := time.ParseInLocation(time.DateOnly, v, reportingZone)
					if err != nil {
						return domain.ErrInvalid
					}
					dates[i] = d.AddDate(0, 0, i).Unix()
				}
			}
			if dates[1] != 0 && dates[0] >= dates[1] {
				return domain.ErrInvalid
			}
			users, err := t.FilterUsers(q.Get("cursor"), status, dates[0], dates[1], 51)
			if err != nil {
				return err
			}
			items := []map[string]any{}
			for _, u := range users[:min(50, len(users))] {
				items = append(items, operationRow(u))
			}
			next := ""
			if len(users) > 50 {
				next = users[49].ID
			}
			output = map[string]any{"items": items, "next": next}
		default:
			return domain.ErrInvalid
		}
		return e
	})
	if err != nil {
		problem(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonReply(w, 200, output)
}
