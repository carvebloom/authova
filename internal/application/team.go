package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

// Delegation is local to the client's current organization. No management
// operator, bearer token, or authority over another project is minted.
type teamManager struct {
	Proof                domain.OrganizationAdmission
	Epoch, ClientVersion int64
}

func managerProof(t orgProofReader, user, client string) (teamManager, error) {
	access, err := resolveOrganization(t, user, client)
	if err != nil {
		return teamManager{}, err
	}
	if access == nil || (access.role != "owner" && access.role != "admin") {
		return teamManager{}, domain.ErrForbidden
	}
	return teamManager{Proof: access.proof, Epoch: access.epoch, ClientVersion: access.clientVersion}, nil
}

func (s *Service) currentManager(t teamSessionReader, scope domain.Scope, handle string) (teamManager, error) {
	session, u, err := s.Sessions().LockedSession(t, scope, handle, true)
	if err != nil {
		return teamManager{}, err
	}
	a, err := t.App()
	if err != nil {
		return teamManager{}, err
	}
	if (a.RequireMFA || u.TOTPSecret != "") && session.MFATime == 0 {
		return teamManager{}, domain.ErrUnauthenticated
	}
	return managerProof(t, u.ID, session.ClientID)
}

type ProjectMember struct {
	UserID, Name, Role, Status, Access string
	MemberVersion, GrantVersion        int64
}
type ProjectRoster struct {
	ClientID, Name, Next string
	Members              []ProjectMember
}

func (s *Service) ProjectRoster(ctx context.Context, scope domain.Scope, handle, after string) (page ProjectRoster, err error) {
	err = s.Store.App(ctx, scope, false, func(t ports.AppTx) error {
		m, e := s.currentManager(t, scope, handle)
		if e != nil {
			return e
		}
		t = t.InOrganization(m.Proof.OrganizationID)
		c, e := t.Client(m.Proof.ClientID)
		if e != nil {
			return e
		}
		page.ClientID, page.Name = c.ClientID, c.Name
		members, e := t.OrganizationMembers(after, 21)
		if e != nil {
			return e
		}
		if len(members) > 20 {
			page.Next = members[19].ID
			members = members[:20]
		}
		grants, err := t.ProjectAdmissions(page.ClientID, members)
		if err != nil {
			return err
		}
		byMember := make(map[string]domain.OrganizationClientAdmission, len(grants))
		for _, g := range grants {
			byMember[g.MemberID] = g
		}
		for _, member := range members {
			g := byMember[member.ID]
			r := ProjectMember{UserID: member.UserID, Name: member.DisplayName, Role: member.Role, Status: member.Status, MemberVersion: member.Version, Access: g.Status, GrantVersion: g.Version}
			page.Members = append(page.Members, r)
		}
		return nil
	})
	return
}

// A team manager may only change an ordinary member's grant for this one RP.
// A concurrent promotion, suspension or admission change invalidates the form.
func (s *Service) ChangeProjectAccess(ctx context.Context, scope domain.Scope, handle, user, status, reason string, memberVersion, grantVersion int64) error {
	return s.Store.App(ctx, scope, true, func(t ports.AppTx) error {
		m, e := s.currentManager(t, scope, handle)
		if e != nil {
			return e
		}
		t = t.InOrganization(m.Proof.OrganizationID)
		target, e := t.OrganizationMember(user)
		if e != nil {
			return e
		}
		if target.Role != "member" || target.Status != "active" || target.Version != memberVersion || user == m.Proof.UserID {
			return domain.ErrForbidden
		}
		o, e := t.Organization()
		if e != nil {
			return e
		}
		_, e = s.Organizations().setAdmission(t, m.Proof.UserID, o, user, m.Proof.ClientID, status, grantVersion, reason)
		return e
	})
}

// Use a sealed, expiring flow, not a login flow: its 64-character keyed ID
// can never be routed by the 43-character browser flow handler. Resending
// replaces the previous proof for the same mailbox and client.
const invitePurpose domain.FlowPurpose = "team_invitation"

func (s *Service) invitationID(app, client, email string) string {
	return s.Digest(app, "team-invite", mustJSON([]string{client, email}))
}

func (s *Service) InviteMember(ctx context.Context, scope domain.Scope, handle, email string, cancel bool) error {
	email, err := secure.Normalize("email", email)
	if err != nil {
		return domain.ErrInvalid
	}
	var limits domain.ResourceLimits
	if !cancel {
		err = s.Store.App(ctx, scope, false, func(t ports.AppTx) error {
			if _, e := s.currentManager(t, scope, handle); e != nil {
				return e
			}
			a, e := t.App()
			limits = a.ResourceLimits()
			return e
		})
		if err != nil {
			return err
		}
		if err = s.Authentication().admitChallenge(ctx, scope.ID(), "email", email, limits); err != nil {
			return err
		}
	}
	return s.Store.App(ctx, scope, true, func(t ports.AppTx) error {
		manager, e := s.currentManager(t, scope, handle)
		if e != nil {
			return e
		}
		client := manager.Proof.ClientID
		id := s.invitationID(scope.ID(), client, email)
		if cancel {
			invite, e := t.Flow(id, true)
			if e != nil {
				return e
			}
			if invite.Purpose != invitePurpose || invite.ClientID != client || s.LiveFlow(invite) != nil {
				return domain.ErrConflict
			}
			invite.Completed = true
			invite.Step = domain.StepCancelled
			if e = t.PutFlow(invite); e != nil {
				return e
			}
			return t.Audit(audit(s, scope.ID(), manager.Proof.UserID, "team.invitation_cancel", client))
		}
		a, e := t.App()
		if e != nil {
			return e
		}
		if a.ResourceLimits() != limits {
			return domain.ErrConflict
		}
		now := s.Now().Unix()
		code := secure.Random(18)
		encoded, e := json.Marshal(manager)
		if e != nil {
			return e
		}
		invite := domain.Flow{ID: id, ClientID: client, Step: "invited", Purpose: invitePurpose, Expires: now + int64(24*time.Hour/time.Second), Data: encoded, CookieDigest: s.Digest(scope.ID(), "accept-invitation:"+id, code)}
		if e = t.PutFlow(invite); e != nil {
			return e
		}
		body := "Team invitation for " + a.Issuer + " (client " + client + "). Start login or registration from that project using this email. On the consent page enter this invitation code: " + code + "\nExpires in 24 hours. Do not share this code."
		if e = t.Enqueue(domain.Message{ID: ID(), AppID: scope.ID(), Kind: "email", Destination: email, Body: body, Created: now, Available: now, Expires: invite.Expires}); e != nil {
			return e
		}
		return t.Audit(audit(s, scope.ID(), manager.Proof.UserID, "team.invitation_send", client))
	})
}

// Joining and issuing consent must commit together. Invitations never restore
// disabled members, update existing roles or bypass credential checks.
func (s *Service) AcceptInvitation(ctx context.Context, scope domain.Scope, flow, code string) (string, error) {
	code = strings.TrimSpace(code)
	if len(code) != 24 {
		return "", domain.ErrForbidden
	}
	return s.Sessions().complete(ctx, scope, flow, func(t ports.AppTx, f *domain.Flow) error {
		if f.Step != domain.StepConsent || f.Purpose != domain.PurposeAuthorize {
			return domain.ErrForbidden
		}
		user, e := authenticatedFlowUser(t, *f, true)
		if e != nil {
			return e
		}
		email, e := secure.Normalize("email", user.Email)
		if e != nil {
			return domain.ErrForbidden
		}
		owner, e := t.FindUser("email", s.Digest(scope.ID(), "identifier:email", email))
		if e != nil || owner.ID != user.ID {
			return domain.ErrForbidden
		}
		id := s.invitationID(scope.ID(), f.ClientID, email)
		invite, e := t.Flow(id, true)
		if errors.Is(e, domain.ErrNotFound) {
			return domain.ErrForbidden
		}
		if e != nil {
			return e
		}
		if invite.ID != id || invite.ClientID != f.ClientID || invite.Purpose != invitePurpose || invite.Step != "invited" || s.LiveFlow(invite) != nil || !secure.Equal(invite.CookieDigest, s.Digest(scope.ID(), "accept-invitation:"+id, code)) {
			return domain.ErrForbidden
		}
		var sender teamManager
		if json.Unmarshal(invite.Data, &sender) != nil {
			return domain.ErrForbidden
		}
		current, e := managerProof(t, sender.Proof.UserID, f.ClientID)
		if e != nil {
			return e
		}
		t = t.InOrganization(current.Proof.OrganizationID)
		if current != sender {
			return domain.ErrForbidden
		}
		o, e := t.Organization()
		if e != nil {
			return e
		}
		actor := sender.Proof.UserID
		if _, e = s.Organizations().setMember(t, actor, o, user.ID, "member", "active", 0, "accepted project invitation"); e != nil {
			return e
		}
		if _, e = s.Organizations().setAdmission(t, actor, o, user.ID, f.ClientID, "active", 0, "accepted project invitation"); e != nil {
			return e
		}
		invite.Completed = true
		invite.Step = domain.StepComplete
		if e = t.PutFlow(invite); e != nil {
			return e
		}
		return t.Audit(audit(s, scope.ID(), user.ID, "team.invitation_accept", f.ClientID))
	})
}
