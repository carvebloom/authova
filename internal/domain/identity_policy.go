package domain

import (
	"slices"
	"time"
)

// ChangeBan invalidates existing sessions on either transition. The caller
// checks operator authority and revokes persisted sessions in the same write.
func (u *User) ChangeBan(disable bool, until, expectedEpoch int64) error {
	from, to := "disabled", "active"
	if disable {
		from, to = "active", "disabled"
	} else {
		until = 0
	}
	if u.Status != from || u.Epoch != expectedEpoch {
		return ErrConflict
	}
	u.Status, u.BanUntil, u.Appeal = to, until, ""
	u.Epoch++
	return nil
}

func (s Session) ActiveFor(u User, now time.Time) bool {
	return u.Status == "active" && s.UserID == u.ID && s.Epoch == u.Epoch && s.Status == "active" && s.ExpiresAt.After(now)
}

func (c Client) AllowsToken(scopes, audiences []string) bool {
	if c.Status != "active" {
		return false
	}
	for _, v := range scopes {
		if !slices.Contains(c.Scopes, v) {
			return false
		}
	}
	for _, v := range audiences {
		if !slices.Contains(c.Audiences, v) {
			return false
		}
	}
	return true
}
