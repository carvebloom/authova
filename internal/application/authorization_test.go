package application

import (
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

type grantFixture struct {
	t      *testing.T
	now    time.Time
	wait   time.Duration
	locked bool
	saved  *domain.Session
}

func (f *grantFixture) Now() time.Time { return f.now }
func (f *grantFixture) User(id string, lock bool) (domain.User, error) {
	if !lock || id != "u" {
		f.t.Fatal("expected user lock")
	}
	f.locked = true
	return domain.User{ID: id, Epoch: 2, Status: "active"}, nil
}
func (f *grantFixture) Session(id string, lock bool) (domain.Session, error) {
	if !lock || id != "s" || !f.locked {
		f.t.Fatal("expected session lock after user lock")
	}
	expiry := f.now.Add(time.Second)
	f.now = f.now.Add(f.wait)
	return domain.Session{ID: id, UserID: "u", Epoch: 2, Status: "active", ExpiresAt: expiry}, nil
}
func (f *grantFixture) PutSession(session domain.Session) error { f.saved = &session; return nil }
func TestGrantChecksExpiryAfterBothLocks(t *testing.T) {
	for _, tc := range []struct {
		wait    time.Duration
		mfa, ok bool
	}{
		{0, false, true}, {time.Second, false, false}, {2 * time.Second, false, false}, {0, true, false},
	} {
		f := &grantFixture{t: t, now: time.Unix(1700000000, 0), wait: tc.wait}
		service := AuthorizationService{clock: f}
		tok := domain.Token{Subject: "u", UserID: "u", SessionID: "s"}
		ok, err := service.RecordGrant(f, &tok, tc.mfa)
		if err != nil || ok != tc.ok || ok != (f.saved != nil) {
			t.Fatalf("wait %s MFA %v grant %v error %v", tc.wait, tc.mfa, ok, err)
		}
		if ok && (tok.Epoch != 2 || !f.saved.LastGrant.Equal(f.now)) {
			t.Fatal("grant marker mismatch")
		}
	}
}
