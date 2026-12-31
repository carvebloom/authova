package sqlstore

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
)

type userinfoRow struct {
	token, session, user    []byte
	mfa                     int
	epoch                   int64
	id, status, client, sid string
	expiry                  int64
}

func (r userinfoRow) Scan(dest ...any) error {
	if r.token == nil {
		return sql.ErrNoRows
	}
	*dest[0].(*[]byte) = r.token
	*dest[1].(*int) = r.mfa
	*dest[2].(*[]byte) = r.session
	*dest[3].(*int64) = r.epoch
	*dest[4].(*string) = r.id
	*dest[5].(*[]byte) = r.user
	*dest[6].(*int64) = 3
	*dest[7].(*string) = r.status
	*dest[8].(*string) = r.client
	*dest[9].(*string) = r.sid
	*dest[10].(*int64) = r.expiry
	return nil
}

func TestUserinfoSnapshotBinding(t *testing.T) {
	reader := activityTx(t)
	seal := func(kind string, value any) []byte {
		t.Helper()
		data, err := reader.seal(kind, value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	row := userinfoRow{
		token:   seal("token", domain.Token{ID: "t", UserID: "u", Subject: "u", ClientID: "c", SessionID: "s", Expires: 100}),
		session: seal("session", domain.Session{ID: "s", UserID: "u", MFATime: 1}),
		user:    seal("user", domain.User{AppID: "app", ID: "u"}),
		id:      "u", status: "active", mfa: 1, epoch: 2, client: "c", sid: "s", expiry: 100,
	}
	tok, user, epoch, err := reader.scanUserinfo("t", row)
	if err != nil || tok.ID != "t" || user.ID != "u" || user.Epoch != 3 || epoch != 2 {
		t.Fatal("valid snapshot rejected", err)
	}
	for name, change := range map[string]func(*userinfoRow){
		"client":  func(r *userinfoRow) { r.client = "other" },
		"session": func(r *userinfoRow) { r.sid = "other" },
		"user":    func(r *userinfoRow) { r.id = "other" },
		"expiry":  func(r *userinfoRow) { r.expiry++ },
		"epoch":   func(r *userinfoRow) { r.epoch = 0 },
		"status":  func(r *userinfoRow) { r.status = "disabled" },
		"policy":  func(r *userinfoRow) { r.mfa = 2 },
		"payload": func(r *userinfoRow) { r.user = seal("user", domain.User{ID: "other", AppID: "app"}) },
		"proof": func(r *userinfoRow) {
			r.session = seal("session", domain.Session{ID: "s", UserID: "other", MFATime: 1})
		},
	} {
		bad := row
		change(&bad)
		if _, _, _, err := reader.scanUserinfo("t", bad); err == nil {
			t.Errorf("accepted inconsistent %s", name)
		}
	}
	if _, _, _, err := reader.scanUserinfo("t", userinfoRow{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("missing token misclassified", err)
	}
}
