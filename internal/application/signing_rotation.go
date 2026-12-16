package application

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"time"
)

func (s *Service) RotateKey(t ports.AppTx, actor, app string, k domain.SigningKey, reasons ...string) error {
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
			old.Retire = s.Now().Add(24 * time.Hour).Unix()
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
	return t.Audit(audit(app, actor, "key.rotate", k.ID, reasons...))
}
