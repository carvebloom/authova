package domain

import (
	"testing"
	"time"
)

func TestChangeBanInvalidatesButNeverRevivesSession(t *testing.T) {
	now := time.Unix(1700000000, 0)
	user := User{ID: "u", Epoch: 3, Status: "active"}
	session := Session{UserID: "u", Epoch: 3, Status: "active", ExpiresAt: now.Add(time.Second)}
	if !session.ActiveFor(user, now) || session.ActiveFor(user, session.ExpiresAt) {
		t.Fatal("expiry boundary")
	}
	if user.ChangeBan(true, 99, 3) != nil || user.BanUntil != 99 || session.ActiveFor(user, now) {
		t.Fatal("ban")
	}
	if user.ChangeBan(false, 0, 3) != ErrConflict || user.Status != "disabled" || user.Epoch != 4 {
		t.Fatal("stale command")
	}
	if user.ChangeBan(false, 0, 4) != nil || user.BanUntil != 0 || user.Epoch != 5 || session.ActiveFor(user, now) {
		t.Fatal("stale session revived")
	}
}
func TestTokenMustStayWithinClientPolicy(t *testing.T) {
	c := Client{Status: "active", Scopes: []string{"openid"}, Audiences: []string{"app"}}
	if !c.AllowsToken(c.Scopes, c.Audiences) || c.AllowsToken([]string{"openid", "other"}, nil) || c.AllowsToken(nil, []string{"other"}) {
		t.Fatal("client ceiling")
	}
	c.Status = "disabled"
	if c.AllowsToken(nil, nil) {
		t.Fatal("disabled client")
	}
}
