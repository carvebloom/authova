package application

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// OrganizationLogin is a consent offer, never a bearer credential. The opaque
// binding prevents a tab from confirming a different account after a cookie swap.
type OrganizationLogin struct {
	Name, Binding string
}

func (s *Service) OrganizationLogin(t teamSessionReader, scope domain.Scope, f domain.Flow, handle string) (OrganizationLogin, error) {
	offer, _, err := s.organizationLogin(t, scope, f, handle)
	return offer, err
}

func (s *Service) organizationLogin(t teamSessionReader, scope domain.Scope, f domain.Flow, handle string) (OrganizationLogin, domain.Session, error) {
	var request struct {
		AllowOrganizationLogin bool
		AgentInstallationID    string
	}
	var empty OrganizationLogin
	var session domain.Session
	if handle == "" || f.Purpose != "authorize" || f.Completed || f.Step != domain.StepChoose || f.UserID != "" ||
		json.Unmarshal(f.Data, &request) != nil || !request.AllowOrganizationLogin || request.AgentInstallationID != "" {
		return empty, session, domain.ErrForbidden
	}
	session, u, err := s.Sessions().LockedSession(t, scope, handle, true)
	if err != nil {
		return empty, session, err
	}
	if session.ClientID == "" || session.ClientID == f.ClientID || session.AuthTime <= 0 || session.AuthTime > s.Now().Unix() ||
		!slices.Equal(session.AMR, []string{"pwd"}) || u.TOTPSecret != "" || u.AdminRole != "" || u.DisplayName == "" {
		return empty, session, domain.ErrForbidden
	}
	app, err := t.App()
	if err != nil {
		return empty, session, err
	}
	if app.RequireMFA || !app.AuthenticationPolicy().PasswordLoginEnabled {
		return empty, session, domain.ErrForbidden
	}
	// App administrator grants live outside the stored user payload.
	if _, e := t.AdminRole(u.ID); e == nil {
		return empty, session, domain.ErrForbidden
	} else if !errors.Is(e, domain.ErrNotFound) {
		return empty, session, e
	}
	var proofs [2]domain.OrganizationAdmission
	for i, id := range []string{session.ClientID, f.ClientID} {
		proof, err := OrganizationProof(t, u.ID, id)
		if err != nil {
			return empty, session, err
		}
		if proof == nil {
			return empty, session, domain.ErrForbidden
		}
		proofs[i] = *proof
	}
	if proofs[0].OrganizationID != proofs[1].OrganizationID {
		return empty, session, domain.ErrForbidden
	}
	// Both proofs come from the same App transaction. Include grant versions so
	// revocation followed by a regrant cannot revive a stale consent screen.
	data, err := json.Marshal(struct {
		Flow, Session string
		Proofs        [2]domain.OrganizationAdmission
	}{f.ID, session.ID, proofs})
	if err != nil {
		return empty, session, err
	}
	return OrganizationLogin{u.DisplayName, s.Digest(scope.ID(), "organization-login", string(data))}, session, nil
}

func (s *Service) CompleteOrganizationLogin(ctx context.Context, scope domain.Scope, id, handle, binding string) (string, error) {
	if handle == "" || binding == "" {
		return "", domain.ErrForbidden
	}
	return s.Sessions().complete(ctx, scope, id, func(t ports.AppTx, f *domain.Flow) error {
		offer, session, err := s.organizationLogin(t, scope, *f, handle)
		if err != nil {
			return err
		}
		if !secure.Equal(binding, offer.Binding) {
			return domain.ErrForbidden
		}
		f.UserID, f.AuthEpoch, f.AuthTime = session.UserID, session.Epoch, session.AuthTime
		f.PrimaryMethod, f.AMR, f.Step = "password", session.AMR, domain.StepConsent
		return nil
	})
}
