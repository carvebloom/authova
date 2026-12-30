package sqlstore

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent/accesstoken"
	"github.com/carvebloom/authova/internal/ent/authorizationcode"
	"github.com/carvebloom/authova/internal/ent/challenge"
	"github.com/carvebloom/authova/internal/ent/flow"
	"github.com/carvebloom/authova/internal/ent/oauthconsent"
	"github.com/carvebloom/authova/internal/ent/refreshfamily"
	"github.com/carvebloom/authova/internal/ent/refreshtoken"
)

func (t *tx) Flow(id string, lock bool) (domain.Flow, error) {
	var out domain.Flow
	q := t.entities().Flow.Query().Where(flow.AppIDEQ(t.app), flow.IDEQ(id))
	if lock && t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return out, classify(e)
	}
	e = t.open("flow", row.Payload, &out)
	return out, e
}
func (t *tx) PutFlow(f domain.Flow) error {
	b, e := t.seal("flow", f)
	if e != nil {
		return e
	}
	q := t.entities().Flow.Create().SetAppID(t.app).SetID(f.ID).SetClientID(f.ClientID).SetExpiresAt(f.Expires).SetPayload(b).OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"payload", "expires_at"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().Flow.Query().Where(flow.AppIDEQ(t.app), flow.IDEQ(f.ID)).Exist(t.ctx)
	})
}
func (t *tx) Consent(user, client string, scopes []string) error {
	payload, e := t.seal("consent", consentV1{user, client, scopes, t.store.now().Unix()})
	if e != nil {
		return e
	}
	q := t.entities().OAuthConsent.Create().SetAppID(t.app).SetID(user).SetClientID(client).SetPayload(payload).OnConflict(t.conflictColumns([]string{"app_id", "user_id", "client_id"}, []string{"payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().OAuthConsent.Query().Where(oauthconsent.AppIDEQ(t.app), oauthconsent.IDEQ(user), oauthconsent.ClientIDEQ(client)).Exist(t.ctx)
	})
}

func (t *tx) Code(digest string, lock bool) (domain.Code, error) {
	c := domain.Code{Digest: digest}
	q := t.entities().AuthorizationCode.Query().Where(authorizationcode.AppIDEQ(t.app), authorizationcode.IDEQ(digest))
	if lock && t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return c, classify(e)
	}
	c.FlowID, c.Expires, c.Used = row.FlowID, row.ExpiresAt, row.Used == 1
	return c, nil
}

func (t *tx) PutCode(c domain.Code) error {
	q := t.entities().AuthorizationCode.Create().SetAppID(t.app).SetID(c.Digest).SetFlowID(c.FlowID).SetExpiresAt(c.Expires).SetUsed(int8(boolInt(c.Used))).OnConflict(t.conflictColumns([]string{"app_id", "digest"}, []string{"used"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().AuthorizationCode.Query().Where(authorizationcode.AppIDEQ(t.app), authorizationcode.IDEQ(c.Digest)).Exist(t.ctx)
	})
}
func (t *tx) Token(id string) (domain.Token, error) {
	var out domain.Token
	row, e := t.entities().AccessToken.Query().Where(accesstoken.AppIDEQ(t.app), accesstoken.IDEQ(id)).Only(t.ctx)
	if e != nil {
		return out, classify(e)
	}
	e = t.open("token", row.Payload, &out)
	out.Revoked = row.Revoked == 1
	return out, e
}

func (t *tx) CreateToken(tok domain.Token) error {
	if !t.write || tok.Revoked {
		return domain.ErrForbidden
	}
	b, e := t.seal("token", tok)
	if e != nil {
		return e
	}
	q := t.entities().AccessToken.Create().SetAppID(t.app).SetID(tok.ID).SetClientID(tok.ClientID).SetNillableUserID(optionalString(tok.UserID)).SetNillableSessionID(optionalString(tok.SessionID)).SetNillableFamilyID(optionalString(tok.FamilyID)).SetExpiresAt(tok.Expires).SetRevoked(0).SetPayload(b)
	return classify(q.Exec(t.ctx), "insert")
}

// Revocation only moves forward. Never reinsert a row removed by maintenance.
func (t *tx) RevokeAccessToken(id string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, err := t.entities().AccessToken.Update().Where(accesstoken.AppIDEQ(t.app), accesstoken.IDEQ(id)).SetRevoked(1).Save(t.ctx)
	return classify(err)
}

// ActiveToken performs one fresh primary snapshot read, including all revocation facts.
func (t *tx) ActiveToken(id string) (domain.Token, error) {
	var tok domain.Token
	var b, sessionData []byte
	var requiresMFA int
	now := t.store.now().Unix()
	e := t.one(activeTokenQuery, t.app, id, now, now, now).Scan(&b, &requiresMFA, &sessionData)
	if e != nil {
		return tok, classify(e)
	}
	e = t.open("token", b, &tok)
	tok.RequiresMFA = requiresMFA == 1
	if e != nil {
		return tok, e
	}
	ok, e := t.tokenMFA(tok.RequiresMFA, tok.UserID, tok.SessionID, sessionData)
	if e != nil {
		return tok, e
	}
	if !ok {
		return tok, domain.ErrUnauthenticated
	}
	return tok, nil
}
func (t *tx) Refresh(digest string, lock bool) (domain.Refresh, error) {
	var out domain.Refresh
	q := t.entities().RefreshToken.Query().Where(refreshtoken.AppIDEQ(t.app), refreshtoken.IDEQ(digest))
	if lock && t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return out, classify(e)
	}
	e = t.open("refresh", row.Payload, &out)
	out.Used = row.Used == 1
	return out, e
}

func (t *tx) CreateRefresh(r domain.Refresh) error {
	if !t.write || r.Used {
		return domain.ErrForbidden
	}
	b, e := t.seal("refresh", r)
	if e != nil {
		return e
	}
	q := t.entities().RefreshToken.Create().SetAppID(t.app).SetID(r.Digest).SetFamilyID(r.FamilyID).SetGeneration(r.Generation).SetUsed(0).SetExpiresAt(r.Expires).SetPayload(b)
	return classify(q.Exec(t.ctx), "insert")
}

// ConsumeRefresh runs after the family and token locks. A missing or already
// consumed generation must not be recreated or advance the rotation.
func (t *tx) ConsumeRefresh(r domain.Refresh) error {
	if !t.write {
		return domain.ErrForbidden
	}
	n, err := t.entities().RefreshToken.Update().Where(
		refreshtoken.AppIDEQ(t.app), refreshtoken.IDEQ(r.Digest), refreshtoken.UsedEQ(0),
		refreshtoken.FamilyIDEQ(r.FamilyID), refreshtoken.GenerationEQ(r.Generation),
	).SetUsed(1).Save(t.ctx)
	if err != nil {
		return classify(err)
	}
	if n != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (t *tx) CreateFamily(id, client, session string, expires int64) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.entities().RefreshFamily.Create().SetID(id).SetAppID(t.app).SetClientID(client).SetSessionID(session).SetExpiresAt(expires).SetRevoked(0).Save(t.ctx)
	return classify(e)
}

func (t *tx) LockFamily(id string) (bool, error) {
	q := t.entities().RefreshFamily.Query().Where(refreshfamily.AppIDEQ(t.app), refreshfamily.IDEQ(id))
	if t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return false, classify(e)
	}
	return row.Revoked == 1 || row.ExpiresAt <= t.store.now().Unix(), nil
}

func (t *tx) RevokeFamily(id string) error {
	if !t.write {
		return domain.ErrForbidden
	}
	_, e := t.entities().RefreshFamily.Update().Where(refreshfamily.AppIDEQ(t.app), refreshfamily.IDEQ(id)).SetRevoked(1).Save(t.ctx)
	return classify(e)
}

func (t *tx) Challenge(id string, lock bool) (domain.Challenge, error) {
	var out domain.Challenge
	q := t.entities().Challenge.Query().Where(challenge.AppIDEQ(t.app), challenge.IDEQ(id))
	if lock && t.write {
		q.ForUpdate()
	}
	row, e := q.Only(t.ctx)
	if e != nil {
		return out, classify(e)
	}
	e = t.open("challenge", row.Payload, &out)
	return out, e
}

func (t *tx) PutChallenge(c domain.Challenge) error {
	b, e := t.seal("challenge", c)
	if e != nil {
		return e
	}
	q := t.entities().Challenge.Create().SetAppID(t.app).SetID(c.ID).SetFlowID(c.FlowID).SetExpiresAt(c.Expires).SetPayload(b).OnConflict(t.conflictColumns([]string{"app_id", "id"}, []string{"payload"})...)
	return t.typedUpsert(func() error { return q.Exec(t.ctx) }, func() (bool, error) {
		return t.entities().Challenge.Query().Where(challenge.AppIDEQ(t.app), challenge.IDEQ(c.ID)).Exist(t.ctx)
	})
}
