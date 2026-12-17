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

func TestEffectiveSessionStatusPrecedence(t *testing.T) {
	now := time.Unix(100, 0)
	user := User{ID: "user", Epoch: 2, Status: "active"}
	session := Session{UserID: user.ID, Epoch: user.Epoch, Status: "active", ExpiresAt: now}
	if session.EffectiveStatus(user, now) != "expired" {
		t.Fatal("expiry must be exclusive")
	}
	user.Epoch++
	if session.EffectiveStatus(user, now) != "revoked" {
		t.Fatal("epoch revocation takes precedence")
	}
	session.Status = "expired"
	if session.EffectiveStatus(user, now) != "expired" {
		t.Fatal("stored terminal state must be preserved")
	}
	session.Status = "active"
	session.ExpiresAt = now.Add(time.Hour)
	user.Epoch = session.Epoch
	user.ID = "other"
	if session.EffectiveStatus(user, now) != "revoked" {
		t.Fatal("wrong owner")
	}
}

func TestManagementProofBoundary(t *testing.T) {
	now := time.Unix(1800000000, 0)
	m := ManagementSession{OperatorID: "actor", Expires: now.Unix() + 1, MFATime: now.Add(-10 * time.Minute).Unix()}
	if !m.ActiveForOperator("actor", now, true) || m.ActiveForOperator("other", now, true) {
		t.Fatal("actor or inclusive MFA boundary")
	}
	m.MFATime--
	if m.ActiveForOperator("actor", now, true) || !m.ActiveForOperator("actor", now, false) {
		t.Fatal("recent MFA is required only for writes")
	}
	if m.ActiveForOperator("actor", now.Add(time.Second), false) {
		t.Fatal("expired read")
	}
	m.Revoked = true
	if m.ActiveForOperator("actor", now, false) {
		t.Fatal("revoked read")
	}
}
