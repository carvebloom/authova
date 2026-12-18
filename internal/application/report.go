package application

import (
	"time"

	"github.com/carvebloom/authova/internal/domain"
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
	Recent   []string       `json:"recent"`
}

var ReportingZone = time.FixedZone("UTC+8", 8*3600)

func DayStart(now time.Time) time.Time {
	y, m, d := now.In(ReportingZone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, ReportingZone)
}

func validReportPeriod(days int) bool {
	return days == 7 || days == 30 || days == 90
}

func Dashboard(t SummaryReader, now time.Time, days int) (Report, error) {
	out := Report{Channels: map[string]int{}, Recent: []string{}}
	if !validReportPeriod(days) {
		return out, domain.ErrInvalid
	}
	today := DayStart(now)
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
		out.Recent = append(out.Recent, a.CreatedAt.In(ReportingZone).Format("2006-01-02 15:04")+" "+a.Action)
	}
	return out, nil
}
