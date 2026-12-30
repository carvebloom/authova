package sqlstore

import (
	"errors"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
)

func TestClientPayloadBoundToRecord(t *testing.T) {
	tx := activityTx(t)
	c := domain.Client{ID: "row", AppID: tx.app, ClientID: "client", Kind: "confidential", Status: "active", SecretDigest: "fixture"}
	payload, err := tx.seal("client", c)
	if err != nil {
		t.Fatal(err)
	}
	row := ent.OAuthClient{ID: c.ID, AppID: c.AppID, ClientID: c.ClientID, Kind: c.Kind, Status: c.Status, Payload: payload}
	if got, err := tx.decodeClient(&row); err != nil || got.SecretDigest != c.SecretDigest {
		t.Fatal("valid record rejected")
	}
	for name, change := range map[string]func(*ent.OAuthClient){
		"app":    func(r *ent.OAuthClient) { r.AppID = "other" },
		"row":    func(r *ent.OAuthClient) { r.ID = "other" },
		"client": func(r *ent.OAuthClient) { r.ClientID = "other" },
		"status": func(r *ent.OAuthClient) { r.Status = "disabled" },
		"kind":   func(r *ent.OAuthClient) { r.Kind = "public" },
	} {
		r := row
		change(&r)
		if got, err := tx.decodeClient(&r); !errors.Is(err, domain.ErrUnavailable) || got.SecretDigest != "" {
			t.Errorf("%s mismatch did not fail closed", name)
		}
	}
}

func TestSigningKeyPayloadBoundToRecord(t *testing.T) {
	tx := activityTx(t)
	k := domain.SigningKey{AppID: tx.app, ID: "first", Private: []byte("fixture")}
	payload, err := tx.seal("key", k)
	if err != nil {
		t.Fatal(err)
	}
	row := &ent.SigningKey{ID: k.ID, AppID: k.AppID, Payload: payload, CurrentKey: 1}
	if keys, err := tx.signingKeyRows([]*ent.SigningKey{row}, nil); err != nil || len(keys) != 1 || !keys[0].Current {
		t.Fatal("valid record rejected")
	}
	swapped := &ent.SigningKey{ID: "second", AppID: k.AppID, Payload: payload}
	if keys, err := tx.signingKeyRows([]*ent.SigningKey{row, swapped}, nil); !errors.Is(err, domain.ErrUnavailable) || keys != nil {
		t.Fatal("returned key material for inconsistent key set")
	}
}

func TestUserPayloadBoundToRecord(t *testing.T) {
	reader := activityTx(t)
	for _, record := range []domain.User{
		{AppID: reader.app, ID: "current"},
		{AppID: reader.app, ID: "another"},
		{AppID: "other", ID: "current"},
	} {
		b, err := reader.seal("user", record)
		if err != nil {
			t.Fatal(err)
		}
		got, err := reader.decodeUser("current", b, 3, "disabled")
		if record.AppID == reader.app && record.ID == "current" {
			if err != nil || got.Status != "disabled" || got.Epoch != 3 || got.ID != record.ID {
				t.Fatal("wrong indexed account")
			}
		} else if !errors.Is(err, domain.ErrUnavailable) || got.ID != "" {
			t.Fatal("mismatched account returned")
		}
	}
}

func TestCurrentSigningKeyMySQL(t *testing.T) {
	s, _ := outboxFixture(t, "mysql")
	ctx := t.Context()
	for _, app := range []string{"first", "second"} {
		if _, err := s.db.ExecContext(ctx, "INSERT INTO apps(id,app_key,slug,name,status,config_version,created_at) VALUES(?,?,?,?,'active',1,0)", app, app, app, app); err != nil {
			t.Fatal(err)
		}
		if err := s.transaction(ctx, app, true, func(x *tx) error {
			if _, e := x.CurrentSigningKey(); !errors.Is(e, domain.ErrUnavailable) {
				t.Fatal("accepted missing or cross-app signer")
			}
			key := domain.SigningKey{AppID: app, ID: "live", Current: true, Private: []byte("synthetic")}
			if err := x.PutKey(key); err != nil {
				return err
			}
			if err := x.exec("INSERT INTO signing_keys(app_id,id,current_key,retire_at,revoked_at,payload) VALUES(?, 'history',0,0,1,?)", app, []byte("unreadable")); err != nil {
				return err
			}
			got, err := x.CurrentSigningKey()
			if err != nil || got.ID != key.ID || got.AppID != app || !got.Current {
				t.Fatal("live signer selection failed", err)
			}
			key.RevokedAt = 1
			if err := x.PutKey(key); err != nil {
				return err
			}
			if _, err = x.CurrentSigningKey(); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("accepted revoked key")
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
