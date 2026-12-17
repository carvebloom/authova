package application

import (
	"slices"
	"strconv"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/google/uuid"
)

const activityPageSize = 20

type deviceReader interface {
	DeviceSessions(userID, before string, limit int) ([]domain.Session, error)
}

// DeviceRecord deliberately excludes session handles, user identifiers and epochs.
type DeviceRecord struct {
	ID        string     `json:"id"`
	Device    string     `json:"device"`
	Created   time.Time  `json:"created"`
	Expires   time.Time  `json:"expires"`
	Methods   []string   `json:"methods"`
	Valid     bool       `json:"valid"`
	Status    string     `json:"status"`
	Network   string     `json:"network"`
	Client    string     `json:"client"`
	LastGrant *time.Time `json:"last_grant,omitempty"`
	Ended     *time.Time `json:"ended,omitempty"`
}

type DevicePage struct {
	Items []DeviceRecord `json:"items"`
	Next  string         `json:"next"`
}

func ListDevices(t deviceReader, u domain.User, before string, now time.Time) (DevicePage, error) {
	if before != "" && (len(before) != 36 || uuid.Validate(before) != nil) {
		return DevicePage{}, domain.ErrInvalid
	}
	rows, err := t.DeviceSessions(u.ID, before, activityPageSize+1)
	if err != nil {
		return DevicePage{}, err
	}
	page := DevicePage{Items: make([]DeviceRecord, 0, min(len(rows), activityPageSize))}
	if len(rows) > activityPageSize {
		rows = rows[:activityPageSize]
		page.Next = rows[len(rows)-1].ID
	}
	for i := range rows {
		s := &rows[i]
		if s.UserID != u.ID {
			return DevicePage{}, domain.ErrUnavailable
		}
		status := s.EffectiveStatus(u, now)
		item := DeviceRecord{
			ID: s.ID, Device: s.Device, Created: s.CreatedAt, Expires: s.ExpiresAt,
			Methods: s.AMR, Valid: status == "active", Status: status,
			Network: s.Network, Client: s.ClientID,
		}
		if !s.LastGrant.IsZero() {
			v := s.LastGrant
			item.LastGrant = &v
		}
		if !s.Ended.IsZero() {
			v := s.Ended
			item.Ended = &v
		}
		page.Items = append(page.Items, item)
	}
	return page, nil
}

type historyReader interface {
	UserEvents(user, kind string, since, before int64, id string, limit int) ([]domain.Audit, error)
}

type HistoryPage struct {
	Items []domain.Audit `json:"items"`
	Next  string         `json:"next"`
}

func UserHistory(t historyReader, user, kind string, days int, before int64, id string, now time.Time) (HistoryPage, error) {
	if !slices.Contains([]string{"all", "auth", "success", "failed", "exit", "moderation"}, kind) || !slices.Contains([]int{1, 7, 30, 90}, days) {
		return HistoryPage{}, domain.ErrInvalid
	}
	since := DayStart(now).AddDate(0, 0, 1-days).Unix()
	items, err := t.UserEvents(user, kind, since, before, id, activityPageSize+1)
	if err != nil {
		return HistoryPage{}, err
	}
	return AuditWindow(items), nil
}

// AuditWindow uses the last visible row, including when multiple events share a second.
func AuditWindow(items []domain.Audit) HistoryPage {
	if len(items) <= activityPageSize {
		return HistoryPage{Items: items}
	}
	last := items[activityPageSize-1]
	return HistoryPage{Items: items[:activityPageSize], Next: strconv.FormatInt(last.CreatedAt.Unix(), 10) + "." + last.ID}
}
