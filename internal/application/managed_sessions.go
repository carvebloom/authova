package application

import "github.com/carvebloom/authova/internal/domain"

type managedSessionReader interface {
	User(id string, lock bool) (domain.User, error)
	Sessions(userID, after string, limit int) ([]domain.Session, error)
}

type managedSessionWriter interface {
	User(id string, lock bool) (domain.User, error)
	Session(id string, lock bool) (domain.Session, error)
	PutSession(domain.Session) error
	Audit(domain.Audit) error
}

func (s AccountsService) ManagedSessions(tx managedSessionReader, userID, after string, limit int) (domain.Page[domain.Session], error) {
	var empty domain.Page[domain.Session]
	user, err := tx.User(userID, false)
	if err != nil {
		return empty, err
	}
	rows, err := tx.Sessions(user.ID, after, limit+1)
	if err != nil {
		return empty, err
	}
	now := s.deps.Now()
	for i := range rows {
		rows[i].Status = rows[i].EffectiveStatus(user, now)
	}
	return domain.PageFromRows(rows, limit, func(row domain.Session) string { return row.ID }), nil
}

func (s AccountsService) RevokeManagedSession(tx managedSessionWriter, app, actor, userID, sessionID, reason string) error {
	if !ValidReason(reason) {
		return domain.ErrInvalid
	}
	user, err := tx.User(userID, false)
	if err != nil {
		return err
	}
	session, err := tx.Session(sessionID, true)
	if err != nil {
		return err
	}
	if session.UserID != user.ID {
		return domain.ErrNotFound
	}
	now := s.deps.Now()
	if session.EffectiveStatus(user, now) != "active" {
		return domain.ErrConflict
	}
	session.Ended = now.UTC()
	session.Status = "revoked"
	if err = tx.PutSession(session); err != nil {
		return err
	}
	event := audit(s.deps, app, actor, "session.revoke", session.ID, reason)
	event.RelatedUser = user.ID
	return tx.Audit(event)
}
