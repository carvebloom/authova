package application

import (
	"strings"

	"github.com/carvebloom/authova/internal/domain"
)

func ValidReason(reason string) bool { return strings.TrimSpace(reason) != "" && len(reason) <= 500 }

func (s AccountsService) EnableUser(t userChange, actor, app, id string, epoch int64, reason string) (domain.User, error) {
	if !ValidReason(reason) {
		return domain.User{}, domain.ErrInvalid
	}
	if e := t.LockOwners(); e != nil {
		return domain.User{}, e
	}
	u, e := t.User(id, true)
	if e != nil {
		return u, e
	}
	if e = u.ChangeBan(false, 0, epoch); e != nil {
		return u, e
	}
	if e = t.PutUser(u); e != nil {
		return u, e
	}
	if e = t.RevokeSessions(u.ID); e != nil {
		return u, e
	}
	return u, t.Audit(audit(app, actor, "user.enable", id, reason))
}

// CheckAuthenticationPolicy is evaluated against current transactional App
// state at proof acceptance and completion, including already-started flows.
func CheckAuthenticationPolicy(t policyReader, f domain.Flow, method, purpose string) error {
	a, e := t.App()
	if e != nil {
		return e
	}
	if a.Status != "active" {
		return domain.ErrForbidden
	}
	p := a.AuthenticationPolicy()
	c, e := t.Client(f.ClientID)
	if e != nil {
		return e
	}
	if c.Status != "active" {
		return domain.ErrForbidden
	}
	if purpose == "register" && !p.RegistrationEnabled {
		return domain.ErrForbidden
	}
	if f.Registered && !p.RegistrationEnabled {
		return domain.ErrForbidden
	}
	// A fixed system Client retains password + enforced MFA for administrators;
	// it does not bypass registration restrictions or grant management authority.
	switch method {
	case "passkey":
		if !p.PasskeyEnabled || c.System {
			return domain.ErrForbidden
		}
	case "password":
		if !p.PasswordLoginEnabled && !c.System {
			return domain.ErrForbidden
		}
	case "email_otp":
		if !p.EmailOTPEnabled {
			return domain.ErrForbidden
		}
	case "phone_otp":
		if !p.PhoneOTPEnabled {
			return domain.ErrForbidden
		}
	case "federated":
		if !p.FederationEnabled {
			return domain.ErrForbidden
		}
		if f.Registered && !p.ExternalRegistrationEnabled {
			return domain.ErrForbidden
		}
	}
	return nil
}
func challengePolicy(t policyReader, f domain.Flow, kind, purpose string) error {
	method := "password"
	if purpose == "login" {
		method = kind + "_otp"
	}
	if purpose == "change_identifier" || purpose == "register" {
		method = ""
	}
	return CheckAuthenticationPolicy(t, f, method, purpose)
}

// registrationMethod preserves password enrollment and permits no-password
// enrollment only for an enabled, verified OTP method. System clients always
// retain password enrollment; this creates no administrator role or authority.
func (s AuthenticationService) registrationMethod(t policyReader, f domain.Flow, password string) (string, error) {
	if err := s.deps.LiveFlow(f); err != nil {
		return "", err
	}
	if f.Purpose != "register" || f.Step != domain.StepSetPassword || f.VerifiedValue == "" || (f.VerifiedKind != "email" && f.VerifiedKind != "phone") {
		return "", domain.ErrForbidden
	}
	a, err := t.App()
	if err != nil {
		return "", err
	}
	c, err := t.Client(f.ClientID)
	if err != nil {
		return "", err
	}
	method := "password"
	if !a.AuthenticationPolicy().PasswordLoginEnabled && !c.System {
		if password != "" {
			return "", domain.ErrForbidden
		}
		method = f.VerifiedKind + "_otp"
	}
	if err = CheckAuthenticationPolicy(t, f, method, "register"); err != nil {
		return "", err
	}
	return method, nil
}
