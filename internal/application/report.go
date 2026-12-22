package application

import (
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type SummaryReader interface {
	Counters(int64, int64) (map[int64]map[string]int, error)
	LiveSessionCount(int64) (int, error)
	RecentAudits(int64, int) ([]domain.Audit, error)
}

// Console-only read models. No raw user, session or credential is serialized.
type dayStats struct {
	Date     string `json:"date"`
	New      int    `json:"new"`
	Active   int    `json:"active"`
	Logins   int    `json:"logins"`
	Verified int    `json:"verified"`
	Failed   int    `json:"failed"`
}

// ReportEvent excludes actors, targets, reasons and all other audit details.
type ReportEvent struct {
	CreatedAt int64  `json:"created_at"`
	Action    string `json:"action"`
}

type Report struct {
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
	Recent   []ReportEvent  `json:"recent"`
}

var ReportingZone = time.FixedZone("UTC+8", 8*3600)

func DayStart(now time.Time) time.Time {
	y, m, d := now.In(ReportingZone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, ReportingZone)
}

func validReportPeriod(days int) bool {
	return days == 7 || days == 30 || days == 90
}

func dashboardWindow(now time.Time, days int) ports.DashboardWindow {
	today := DayStart(now)
	return ports.DashboardWindow{
		From: today.AddDate(0, 0, 1-max(days, 30)).Unix(), To: today.Unix(),
		Since: today.AddDate(0, 0, 1-days).Unix(), At: now.Unix(),
	}
}

func Dashboard(t SummaryReader, now time.Time, days int) (Report, error) {
	if !validReportPeriod(days) {
		return Report{}, domain.ErrInvalid
	}
	w := dashboardWindow(now, days)
	counters, err := t.Counters(w.From, w.To)
	if err != nil {
		return Report{}, err
	}
	sessions, err := t.LiveSessionCount(w.At)
	if err != nil {
		return Report{}, err
	}
	events, err := t.RecentAudits(w.Since, ports.MaxDashboardEvents)
	if err != nil {
		return Report{}, err
	}
	return renderDashboard(ports.DashboardSummary{Counters: counters, Sessions: sessions, Recent: events}, w, days), nil
}

// Both query strategies share the same time window and presentation rules.
func renderDashboard(summary ports.DashboardSummary, w ports.DashboardWindow, days int) Report {
	out := Report{Channels: make(map[string]int, 4), Recent: make([]ReportEvent, 0, len(summary.Recent)), Sessions: summary.Sessions, Days: make([]dayStats, days)}
	today := time.Unix(w.To, 0).In(ReportingZone)
	first := time.Unix(w.Since, 0).In(ReportingZone)
	counters := summary.Counters
	totals := counters[0]
	out.Total, out.Active, out.Disabled = totals["total"], totals["active"], totals["disabled"]
	out.MFA, out.Flagged, out.Appeals = totals["mfa"], totals["flagged"], totals["appeals"]
	for _, ch := range []string{"email", "phone", "other", "unknown"} {
		out.Channels[ch] = totals[ch]
	}
	for i := range out.Days {
		date := first.AddDate(0, 0, i)
		d := counters[date.Unix()]
		row := &out.Days[i]
		row.Date = date.Format(time.DateOnly)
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
	for _, a := range summary.Recent {
		out.Recent = append(out.Recent, ReportEvent{CreatedAt: a.CreatedAt.Unix(), Action: a.Action})
	}
	return out
}
