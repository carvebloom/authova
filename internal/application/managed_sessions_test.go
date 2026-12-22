package application

import (
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

type sessionManagementProbe struct {
	user    domain.User
	session domain.Session
	event   domain.Audit
}

func (p *sessionManagementProbe) User(string, bool) (domain.User, error) { return p.user, nil }
func (p *sessionManagementProbe) Session(_ string, lock bool) (domain.Session, error) {
	if !lock {
		return domain.Session{}, domain.ErrForbidden
	}
	return p.session, nil
}
func (p *sessionManagementProbe) PutSession(row domain.Session) error { p.session = row; return nil }
func (p *sessionManagementProbe) Audit(event domain.Audit) error      { p.event = event; return nil }
func (p *sessionManagementProbe) Sessions(string, string, int) ([]domain.Session, error) {
	return []domain.Session{p.session}, nil
}

func TestManagedSessionStatusAndAuditClock(t *testing.T) {
	stamp := time.Date(2022, 1, 1, 0, 0, 0, 0, ReportingZone)
	svc := &Service{}
	WithClock(func() time.Time { return stamp })(svc)
	accounts := svc.Accounts()
	p := &sessionManagementProbe{user: domain.User{ID: "user", Status: "active"}, session: domain.Session{ID: "s", UserID: "user", Status: "active", ExpiresAt: stamp}}
	revoke := func() error { return accounts.RevokeManagedSession(p, "app", "operator", "user", "s", "reason") }
	check := func(want string, errWant error) {
		t.Helper()
		page, err := accounts.ManagedSessions(p, "user", "", 10)
		if err != nil || len(page.Items) != 1 || page.Items[0].Status != want {
			t.Fatalf("expected %s", want)
		}
		if err := revoke(); !errors.Is(err, errWant) {
			t.Fatalf("revoke %s: %v", want, err)
		}
	}
	check("expired", domain.ErrConflict)
	p.session.ExpiresAt = stamp.Add(time.Minute)
	p.user.Status = "disabled"
	check("revoked", domain.ErrConflict)
	p.user.Status = "active"
	p.session.UserID = "other"
	check("revoked", domain.ErrNotFound)
	if p.event.ID != "" || p.session.Status != "active" {
		t.Fatal("refused operation wrote state")
	}
	p.session.UserID = "user"
	check("active", nil)
	if p.session.Status != "revoked" || p.session.Ended != stamp.UTC() || p.event.CreatedAt != stamp.UTC() || p.event.RelatedUser != "user" || p.event.SubjectID != "s" || p.event.Action != "session.revoke" {
		t.Fatal("revoke and audit must use the business clock and correct subject")
	}
}
