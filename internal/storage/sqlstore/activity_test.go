package sqlstore

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/secure"
)

func activityTx(t *testing.T) *tx {
	t.Helper()
	vault, err := secure.NewVault(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return &tx{store: &Store{vault: vault}, app: "app"}
}

func TestSessionIndexBindingAndBulkRevocation(t *testing.T) {
	reader := activityTx(t)
	record := domain.Session{ID: "s", UserID: "u", Status: "active", Epoch: 3, HandleDigest: "digest", ExpiresAt: time.Unix(101, 400)}
	payload, err := reader.seal("session", record)
	if err != nil {
		t.Fatal(err)
	}
	row := ent.Session{AppID: "app", ID: "s", UserID: "u", HandleDigest: "digest", SessionEpoch: 3, ExpiresAt: 101, Status: "revoked", Payload: payload}
	got, err := reader.decodeSession(&row)
	if err != nil || got.Status != "revoked" || got.ID != "s" {
		t.Fatal("bulk revocation must override sealed status")
	}
	for name, change := range map[string]func(*ent.Session){
		"app":    func(r *ent.Session) { r.AppID = "other" },
		"id":     func(r *ent.Session) { r.ID = "other" },
		"user":   func(r *ent.Session) { r.UserID = "other" },
		"handle": func(r *ent.Session) { r.HandleDigest = "other" },
		"epoch":  func(r *ent.Session) { r.SessionEpoch++ },
		"expiry": func(r *ent.Session) { r.ExpiresAt++ },
	} {
		changed := row
		change(&changed)
		if value, err := reader.decodeSession(&changed); !errors.Is(err, domain.ErrUnavailable) || value.ID != "" {
			t.Errorf("accepted inconsistent %s", name)
		}
	}
}

func TestUserHistoryIndexBinding(t *testing.T) {
	reader := activityTx(t)
	event := domain.Audit{ID: "e", AppID: "app", RelatedUser: "u", Action: "session.logout", CreatedAt: time.Unix(101, 900)}
	payload, err := reader.seal("audit", event)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reader.decodeUserEvent(payload, "u", "e", 101, 101, exitEvent); err != nil || got.ID != "e" {
		t.Fatal("valid related-user event missing")
	}
	for _, tc := range []struct {
		user, id        string
		indexed, stored int64
		kind            int
	}{
		{"other", "e", 101, 101, exitEvent},
		{"u", "other", 101, 101, exitEvent},
		{"u", "e", 100, 101, exitEvent},
		{"u", "e", 101, 100, exitEvent},
		{"u", "e", 100, 100, exitEvent},
		{"u", "e", 101, 101, loginEvent},
	} {
		if got, err := reader.decodeUserEvent(payload, tc.user, tc.id, tc.indexed, tc.stored, tc.kind); !errors.Is(err, domain.ErrUnavailable) || got.ID != "" {
			t.Errorf("accepted inconsistent event %+v", tc)
		}
	}
}

func TestConnectionPayloadBoundToRow(t *testing.T) {
	tx := activityTx(t)
	payload, err := tx.seal("connection", domain.Connection{ID: "first", Secret: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := tx.decodeConnection("first", payload)
	if err != nil || c.Secret != "fixture" || c.ProviderType != "oidc" || c.Version != 1 {
		t.Fatal("legacy connection did not round trip")
	}
	for _, id := range []string{"second", ""} {
		c, err = tx.decodeConnection(id, payload)
		if !errors.Is(err, domain.ErrUnavailable) || c != (domain.Connection{}) {
			t.Fatal("returned credentials for a different row")
		}
	}
}
