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
	counters, e := t.Counters(today.AddDate(0, 0, 1-max(days, 30)).Unix(), today.Unix())
	if e != nil {
		return out, e
	}
	totals := counters[0]
	out.Total, out.Active, out.Disabled = totals["total"], totals["active"], totals["disabled"]
	out.MFA, out.Flagged, out.Appeals = totals["mfa"], totals["flagged"], totals["appeals"]
	for _, ch := range []string{"email", "phone", "other", "unknown"} {
		out.Channels[ch] = totals[ch]
	}
	for i := range out.Days {
		d := counters[first.AddDate(0, 0, i).Unix()]
		row := &out.Days[i]
		row.New, row.Active, row.Logins, row.Verified, row.Failed = d["new"], d["unique"], d["logins"], d["verified"], d["failed"]
	}
	for i := 0; i < 30; i++ {
		n := counters[today.AddDate(0, 0, -i).Unix()]["latest"]
		out.MAU += n
		if i < 7 {
			out.WAU += n
		}
	}
	out.DAU = out.Days[days-1].Active
	out.Alerts = counters[today.Unix()]["alerts"]
	out.Sessions, e = t.LiveSessionCount(now.Unix())
	if e != nil {
		return out, e
	}
	events, e := t.RecentAudits(first.Unix(), 6)
	if e != nil {
		return out, e
	}
	for _, a := range events {
		out.Recent = append(out.Recent, a.CreatedAt.In(reportingZone).Format("2006-01-02 15:04")+" "+a.Action)
	}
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
	last, failures, e := t.UserSignals(u.ID, dayStart(now).Unix())
	if e != nil {
		return nil, e
	}
	if last > 0 && last >= dayStart(now).AddDate(0, 0, -89).Unix() {
		out["last"] = time.Unix(last, 0).UTC()
	}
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
			limit := 50
			if raw := q.Get("limit"); raw != "" {
				n, err := strconv.Atoi(raw)
				if err != nil || !slices.Contains([]int{20, 50, 100}, n) {
					return domain.ErrInvalid
				}
				limit = n
			}
			before, id, err := pagePosition(q.Get("cursor"))
			if err != nil {
				return err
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
			users, err := t.Directory(ports.DirectoryFilter{Filter: status, From: dates[0], To: dates[1], Before: before, ID: id, Limit: limit + 1})
			if err != nil {
				return err
			}
			items := []map[string]any{}
			for _, u := range users[:min(limit, len(users))] {
				items = append(items, operationRow(u))
			}
			next := ""
			if len(users) > limit {
				last := users[limit-1]
				next = strconv.FormatInt(last.CreatedAt.Unix(), 10) + "." + last.ID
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
