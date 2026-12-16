package application

import "github.com/carvebloom/authova/internal/domain"

// AuthorizationService rechecks current client and subject policy in the
// transaction that issues the token. It cannot begin or commit transactions.
type AuthorizationService struct{ clock clock }

func (s *Service) Authorization() AuthorizationService { return AuthorizationService{clock: s} }

type grantClientReader interface {
	Client(string) (domain.Client, error)
}

func (s AuthorizationService) GrantClient(t grantClientReader, tok domain.Token) (domain.Client, error) {
	client, err := t.Client(tok.ClientID)
	if err != nil {
		return domain.Client{}, err
	}
	if !client.AllowsToken(tok.Scopes, tok.Audiences) || client.System && tok.UserID == "" {
		return domain.Client{}, domain.ErrForbidden
	}
	return client, nil
}

type grantTx interface {
	User(string, bool) (domain.User, error)
	Session(string, bool) (domain.Session, error)
	PutSession(domain.Session) error
}

// RecordGrant locks user before session. The marker commits with the token.
// A false result without an error is a stale grant, not a storage outage.
func (s AuthorizationService) RecordGrant(t grantTx, tok *domain.Token, requireMFA bool) (bool, error) {
	u, err := t.User(tok.UserID, true)
	if err != nil {
		return false, err
	}
	session, err := t.Session(tok.SessionID, true)
	if err != nil {
		return false, err
	}
	// Locks may block until after expiry. Never reuse the request start time.
	now := s.clock.Now()
	if requireMFA && session.MFATime == 0 || tok.Subject != u.ID || !session.ActiveFor(u, now) || session.ExpiresAt.Unix() <= now.Unix() {
		return false, nil
	}
	tok.Epoch = u.Epoch
	session.LastGrant = now.UTC()
	if err = t.PutSession(session); err != nil {
		return false, err
	}
	return true, nil
}
