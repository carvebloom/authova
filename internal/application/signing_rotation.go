package application

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"time"

	"github.com/carvebloom/authova/internal/domain"
)

func (s SigningService) NewSigningKey(app string) (domain.SigningKey, error) {
	k, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		return domain.SigningKey{}, e
	}
	return domain.SigningKey{ID: ID(), AppID: app, Private: x509.MarshalPKCS1PrivateKey(k), Current: true, Created: s.clock.Now().Unix()}, nil
}

func (s SigningService) RotateKey(t signingTx, actor, app string, k domain.SigningKey, reasons ...string) error {
	if e := t.LockOwners(); e != nil {
		return e
	}
	a, e := t.App()
	if e != nil {
		return e
	}
	if a.Status == domain.Quarantined {
		return domain.ErrConflict
	}
	keys, e := t.Keys()
	if e != nil {
		return e
	}
	for _, old := range keys {
		if old.Current {
			old.Current = false
			old.Retire = s.clock.Now().Add(24 * time.Hour).Unix()
			if e = t.PutKey(old); e != nil {
				return e
			}
		}
	}
	if e = t.PutKey(k); e != nil {
		return e
	}
	a.KeyEpoch++
	a.Version++
	if e = t.UpdateAppConfig(a); e != nil {
		return e
	}
	return t.Audit(audit(s.clock, app, actor, "key.rotate", k.ID, reasons...))
}

// RevokeSigningKey changes the verification generation in the same transaction.
// Cached verifiers use a generation from the primary liveness statement, never
// an App routing cache; other replicas observe revocation without a pub/sub race.
func (s SigningService) RevokeSigningKey(t signingTx, actor, app, id string, version int64, replacement domain.SigningKey, reason string) (string, int64, error) {
	if !ValidReason(reason) {
		return "", 0, domain.ErrInvalid
	}
	if e := t.LockOwners(); e != nil {
		return "", 0, e
	}
	a, e := t.App()
	if e != nil {
		return "", 0, e
	}
	if a.Status == domain.Quarantined {
		return "", 0, domain.ErrConflict
	}
	if a.Version != version {
		return "", 0, domain.ErrConflict
	}
	keys, e := t.Keys()
	if e != nil {
		return "", 0, e
	}
	var found *domain.SigningKey
	for i := range keys {
		if keys[i].ID == id {
			found = &keys[i]
			break
		}
	}
	if found == nil {
		return "", 0, domain.ErrNotFound
	}
	if found.RevokedAt != 0 {
		return "", 0, domain.ErrConflict
	}
	newID := ""
	if found.Current {
		newID = replacement.ID
		if newID == "" || replacement.AppID != app {
			return "", 0, domain.ErrInvalid
		}
	}
	found.Current = false
	found.RevokedAt = s.clock.Now().Unix()
	found.Retire = found.RevokedAt
	if e = t.PutKey(*found); e != nil {
		return "", 0, e
	}
	if newID != "" {
		if e = t.PutKey(replacement); e != nil {
			return "", 0, e
		}
	}
	a.KeyEpoch++
	a.Version++
	if e = t.UpdateAppConfig(a); e != nil {
		return "", 0, e
	}
	if e = t.Audit(audit(s.clock, app, actor, "key.revoke", id, reason)); e != nil {
		return "", 0, e
	}
	return newID, a.Version, nil
}
