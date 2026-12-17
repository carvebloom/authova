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
	return s.EffectiveStatus(u, now) == "active"
}

// EffectiveStatus keeps stored terminal states and distinguishes revocation
// from expiry. An epoch change wins even if the session has since expired.
func (s Session) EffectiveStatus(u User, now time.Time) string {
	switch {
	case s.Status != "active":
		return s.Status
	case s.UserID != u.ID || s.Epoch != u.Epoch || u.Status != "active":
		return "revoked"
	case !s.ExpiresAt.After(now):
		return "expired"
	default:
		return "active"
	}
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

// ActiveForOperator binds session validity to a single actor and instant.
// Writes require the existing ten-minute MFA window, inclusive at its boundary.
func (m ManagementSession) ActiveForOperator(id string, now time.Time, write bool) bool {
	return id != "" && m.OperatorID == id && !m.Revoked && m.Expires > now.Unix() &&
		(!write || m.MFATime >= now.Add(-10*time.Minute).Unix())
}
