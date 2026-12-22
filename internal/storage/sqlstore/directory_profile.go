package sqlstore

import (
	"encoding/json"

	"github.com/carvebloom/authova/internal/domain"
)

// directoryProfile is the complete allowlist for encrypted directory fields.
// Never project a credential, identifier, recovery digest or appeal text here.
type directoryProfile struct {
	Version  int
	Name     string
	Revision int64
	Reset    bool
	Password bool
}

func profileOf(u domain.User) directoryProfile {
	return directoryProfile{Version: 1, Name: u.DisplayName, Revision: u.ReviewVersion, Reset: u.ResetRequired, Password: u.PasswordHash != ""}
}

func (t *tx) sealDirectory(u domain.User) ([]byte, error) {
	if u.AppID != t.app || u.ID == "" {
		return nil, domain.ErrForbidden
	}
	data, err := json.Marshal(profileOf(u))
	if err != nil {
		return nil, domain.ErrUnavailable
	}
	return t.store.vault.Seal(t.app+":directory:"+u.ID, data)
}

func (t *tx) readDirectory(id string, data []byte) (directoryProfile, error) {
	var profile directoryProfile
	plain, err := t.store.vault.Open(t.app+":directory:"+id, data)
	if err != nil || json.Unmarshal(plain, &profile) != nil || profile.Version != 1 {
		return directoryProfile{}, domain.ErrUnavailable
	}
	return profile, nil
}
