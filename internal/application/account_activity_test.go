package application

import (
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

type deviceWindow struct {
	user, before string
	limit        int
	rows         []domain.Session
}

func (w *deviceWindow) DeviceSessions(user, before string, limit int) ([]domain.Session, error) {
	w.user, w.before, w.limit = user, before, limit
	return w.rows, nil
}

func TestDeviceWindowUsesLastVisibleSession(t *testing.T) {
	now := time.Unix(100, 0)
	u := domain.User{ID: "user", Status: "active", Epoch: 7}
	w := &deviceWindow{}
	cursor := ID()
	for i := 0; i < 21; i++ {
		w.rows = append(w.rows, domain.Session{ID: ID(), UserID: u.ID, Status: "active", Epoch: u.Epoch, ExpiresAt: now.Add(time.Hour)})
	}
	w.rows[0].ExpiresAt = now
	w.rows[1].Epoch--
	w.rows[1].Ended = now
	page, err := ListDevices(w, u, cursor, now)
	if err != nil || w.limit != 21 || w.user != u.ID || w.before != cursor || len(page.Items) != 20 || page.Next != w.rows[19].ID {
		t.Fatal("unexpected device window or cursor")
	}
	if page.Items[0].Status != "expired" || page.Items[0].Valid || page.Items[1].Status != "revoked" || page.Items[1].Valid || !page.Items[2].Valid {
		t.Fatal("effective session state")
	}
	if page.Items[0].Ended != nil || page.Items[1].Ended == nil || !page.Items[1].Ended.Equal(now) {
		t.Fatal("incorrect optional timestamps")
	}
	w.rows = w.rows[:20]
	page, err = ListDevices(w, u, "", now)
	if err != nil || page.Next != "" || len(page.Items) != 20 {
		t.Fatal("exact page should not offer a continuation")
	}
	w.rows[19].UserID = "other"
	page, err = ListDevices(w, u, "", now)
	if !errors.Is(err, domain.ErrUnavailable) || len(page.Items) != 0 {
		t.Fatal("mixed user page must be rejected without returning partial data")
	}
}
