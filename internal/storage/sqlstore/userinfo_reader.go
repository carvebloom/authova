package sqlstore

import (
	"context"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/observability"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/resource"

	"go.opentelemetry.io/otel/attribute"
)

var _ ports.UserinfoReader = (*Store)(nil)

// Use the same live grants, session, family and account checks as ActiveToken.
// Never split this into independent autocommit reads.
const userinfoQuery = `SELECT x.payload,a.require_mfa,` + sessionProof + `,
 a.key_epoch,u.id,u.payload,u.session_epoch,u.status,x.client_id,x.session_id,x.expires_at` + activeTokenFrom + ` AND x.user_id IS NOT NULL`

func (s *Store) ReadUserinfo(ctx context.Context, scope domain.Scope, id string) (token domain.Token, user domain.User, epoch int64, err error) {
	if scope.ID() == "" || id == "" {
		return domain.Token{}, domain.User{}, 0, domain.ErrForbidden
	}
	if s.Admission != nil {
		release, err := s.Admission.Acquire(ctx, scope.ID(), resource.Database)
		if err != nil {
			return domain.Token{}, domain.User{}, 0, err
		}
		defer release()
	}
	started := time.Now()
	ctx, span := observability.Start(ctx, "db.userinfo", attribute.String("db.system.name", s.dialect))
	defer func() {
		observability.End(span, err)
		if s.ObserveTransaction != nil {
			s.ObserveTransaction(false, time.Since(started), err)
		}
	}()
	stmt, err := s.prepareRead(ctx, &s.userinfo, userinfoQuery)
	if err != nil {
		return token, user, epoch, classify(err)
	}
	now := s.now().Unix()
	row := stmt.QueryRowContext(ctx, scope.ID(), id, now, now, now)
	decoder := &tx{store: s, ctx: ctx, app: scope.ID()}
	return decoder.scanUserinfo(id, row)
}

func (t *tx) scanUserinfo(id string, row introspectionRow) (domain.Token, domain.User, int64, error) {
	var payload, proof, account []byte
	var mfa int
	var epoch, sessionEpoch, expiry int64
	var uid, status, client, sid string
	var tok domain.Token
	if err := row.Scan(&payload, &mfa, &proof, &epoch, &uid, &account, &sessionEpoch, &status, &client, &sid, &expiry); err != nil {
		return domain.Token{}, domain.User{}, 0, classify(err)
	}
	if err := t.open("token", payload, &tok); err != nil {
		return domain.Token{}, domain.User{}, 0, err
	}
	if tok.Revoked || tok.ID != id || tok.UserID != uid || tok.Subject != uid || uid == "" ||
		tok.SessionID != sid || tok.ClientID != client || tok.Expires != expiry ||
		epoch <= 0 || status != "active" || (mfa != 0 && mfa != 1) {
		return domain.Token{}, domain.User{}, 0, domain.ErrUnavailable
	}
	ok, err := t.tokenMFA(mfa == 1, uid, sid, proof)
	if err != nil {
		return domain.Token{}, domain.User{}, 0, err
	}
	if !ok {
		return domain.Token{}, domain.User{}, 0, domain.ErrForbidden
	}
	user, err := t.decodeUser(uid, account, sessionEpoch, status)
	if err != nil {
		return domain.Token{}, domain.User{}, 0, err
	}
	return tok, user, epoch, nil
}
