package transport

import (
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

func (s *Server) operations(w http.ResponseWriter, r *http.Request, call *managementCall) {
	var output any
	q := r.URL.Query()
	mode := q.Get("view")
	err := s.Service.ManageOperations(call.ctx, bearer(r), call.scope, call.write, func(t ports.AppTx, actor domain.Operator) error {
		now := s.Service.Now()
		if mode == "rule" || mode == "work" {
			var err error
			output, err = s.governance(r, call, t, actor, mode)
			return err
		}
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
			pending, e := s.Service.SubmitUsers(t, actor, call.scope.ID(), c)
			if e != nil {
				return e
			}
			if pending != "" {
				output = map[string]any{"pending": pending, "changed": 0}
			} else {
				output = map[string]int{"changed": len(c.Targets)}
			}
			return nil
		}
		var e error
		switch mode {
		case "access":
			output, e = s.Service.OperationAccess(t, actor)
		case "audit":
			output, e = auditPage(t, q)
		case "summary":
			n, _ := strconv.Atoi(q.Get("days"))
			output, e = application.Dashboard(t, now, n)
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
			output, e = application.UserRecord(t, u, now)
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
			dates, err := calendarRange(q)
			if err != nil {
				return err
			}
			users, err := t.Directory(ports.DirectoryFilter{Filter: status, From: dates[0], To: dates[1], Before: before, ID: id, Limit: limit + 1})
			if err != nil {
				return err
			}
			items := []application.AccountRow{}
			for _, u := range users[:min(limit, len(users))] {
				items = append(items, application.AccountSummary(u))
			}
			next := ""
			if len(users) > limit {
				last := users[limit-1]
				next = strconv.FormatInt(last.CreatedAt.Unix(), 10) + "." + last.ID
			}
			output = application.AccountPage{Items: items, Next: next}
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

func calendarRange(q url.Values) ([2]int64, error) {
	var dates [2]int64
	for i, key := range []string{"from", "to"} {
		if v := q.Get(key); v != "" {
			d, err := time.ParseInLocation(time.DateOnly, v, application.ReportingZone)
			if err != nil {
				return dates, domain.ErrInvalid
			}
			dates[i] = d.AddDate(0, 0, i).Unix()
		}
	}
	if dates[1] != 0 && dates[0] >= dates[1] {
		return dates, domain.ErrInvalid
	}
	return dates, nil
}

var auditTerm = regexp.MustCompile(`^[a-zA-Z0-9:_.-]{1,128}$`)

func auditPage(t ports.AuditTx, q url.Values) (any, error) {
	for _, key := range []string{"actor", "subject", "action"} {
		if v := q.Get(key); v != "" && !auditTerm.MatchString(v) {
			return nil, domain.ErrInvalid
		}
	}
	dates, err := calendarRange(q)
	if err != nil {
		return nil, err
	}
	before, id, err := pagePosition(q.Get("cursor"))
	if err != nil {
		return nil, err
	}
	items, err := t.SearchAudit(ports.AuditFilter{From: dates[0], To: dates[1], Before: before, ID: id, Actor: q.Get("actor"), Subject: q.Get("subject"), Action: q.Get("action")})
	if err != nil {
		return nil, err
	}
	var next string
	if len(items) > 20 {
		last := items[19]
		next = strconv.FormatInt(last.CreatedAt.Unix(), 10) + "." + last.ID
		items = items[:20]
	}
	return struct {
		Items []domain.Audit `json:"items"`
		Next  string         `json:"next_cursor"`
	}{items, next}, nil
}

func (s *Server) governance(r *http.Request, call *managementCall, t ports.AppTx, actor domain.Operator, mode string) (any, error) {
	q := r.URL.Query()
	if call.write && (r.Method != "POST" || len(q) != 1) {
		return nil, domain.ErrInvalid
	}
	if mode == "rule" {
		if actor.Role != "owner" {
			return nil, domain.ErrForbidden
		}
		if !call.write {
			return t.Rule(q.Get("principal"), false)
		}
		var c application.RuleChange
		if decode(r, &c) != nil {
			return nil, domain.ErrInvalid
		}
		if err := s.Service.ChangeRule(t, actor, call.scope.ID(), c); err != nil {
			return nil, err
		}
		return t.Rule(c.Principal, false)
	}
	if !call.write {
		if q.Has("id") {
			if q.Has("cursor") || len(q["id"]) != 1 {
				return nil, domain.ErrInvalid
			}
			return s.Service.CompletedReport(t, actor, q.Get("id"))
		}
		return s.Service.Jobs(t, actor, q.Get("cursor"))
	}
	var c application.JobCommand
	if decode(r, &c) != nil {
		return nil, domain.ErrInvalid
	}
	return s.Service.ChangeJob(t, actor, call.scope.ID(), c)
}
