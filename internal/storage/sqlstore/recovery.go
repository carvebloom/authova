package sqlstore

import (
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ent"
	"github.com/carvebloom/authova/internal/ent/flow"
	"github.com/carvebloom/authova/internal/ent/managementsession"
	"github.com/carvebloom/authova/internal/ent/session"
	"github.com/carvebloom/authova/internal/ports"
)

// RecoveryBatch is deliberately restricted to a closed set of scoped facts.
// The ingress and all other writers must be stopped before maintenance. Each
// page commits independently; a failed page leaves the App fence in place.
func (t *tx) RecoveryBatch(kind domain.RecoveryFact, after string, limit int) (domain.RecoveryBatch, error) {
	var out domain.RecoveryBatch
	if limit < 1 || limit > ports.MaxRecoveryPage {
		return out, domain.ErrInvalid
	}
	if !t.write || t.app == "" {
		return out, domain.ErrForbidden
	}
	var table, update string
	switch kind {
	case domain.RecoverySessions:
		return t.recoverSessions(after, limit)
	case domain.RecoveryFamilies:
		table = "refresh_families"
		update = "revoked=1 WHERE revoked=0"
	case domain.RecoveryFlows:
		return t.recoverFlows(after, limit)
	case domain.RecoveryOrganizationMembers:
		table = "organization_members"
		update = "status='disabled',config_version=config_version+1 WHERE status<>'disabled'"
	case domain.RecoveryOrganizationAdmissions:
		table = "organization_client_admissions"
		update = "status='revoked',config_version=config_version+1 WHERE status<>'revoked'"
	default:
		return out, domain.ErrInvalid
	}
	rows, err := t.rows("SELECT id FROM "+table+" WHERE app_id=? AND id>? ORDER BY id LIMIT ? FOR UPDATE", t.app, after, limit)
	if err != nil {
		return out, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return out, classify(err)
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, classify(err)
	}
	if len(ids) == 0 {
		return out, nil
	}
	// Only typed, unsealed facts can use a set update. Bind exactly the locked
	// IDs, never an open range. Already-fenced rows retain their version.
	args := make([]any, 1, len(ids)+1)
	args[0] = t.app
	for _, id := range ids {
		args = append(args, id)
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	n, err := t.execCount("UPDATE "+table+" SET "+update+" AND app_id=? AND id IN ("+in+")", args...)
	if err != nil {
		return out, err
	}
	return domain.RecoveryBatch{Scanned: len(ids), Changed: int(n), After: ids[len(ids)-1]}, nil
}

// Read sealed records once under lock. Keep the domain decoders and
// re-seal each changed payload so the indexed state and envelope agree.
func (t *tx) recoverSessions(after string, limit int) (domain.RecoveryBatch, error) {
	var out domain.RecoveryBatch
	q := t.entities().Session.Query().Where(session.AppIDEQ(t.app), session.IDGT(after)).
		Order(ent.Asc(session.FieldID)).ForUpdate()
	items, err := t.sessionPage(q, limit)
	if err != nil {
		return out, err
	}
	for _, item := range items {
		if item.Status != "revoked" {
			item.Status = "revoked"
			if err := t.PutSession(item); err != nil {
				return out, err
			}
			out.Changed++
		}
		out.Scanned++
		out.After = item.ID
	}
	return out, nil
}

func (t *tx) recoverFlows(after string, limit int) (domain.RecoveryBatch, error) {
	var out domain.RecoveryBatch
	rows, err := t.entities().Flow.Query().Where(flow.AppIDEQ(t.app), flow.IDGT(after)).
		Order(ent.Asc(flow.FieldID)).Limit(limit).ForUpdate().All(t.ctx)
	if err != nil {
		return out, classify(err)
	}
	for _, row := range rows {
		var item domain.Flow
		if err := t.open("flow", row.Payload, &item); err != nil {
			return out, err
		}
		if item.ID != row.ID || item.ClientID != row.ClientID || item.Expires != row.ExpiresAt {
			return out, domain.ErrUnavailable
		}
		if item.Expires != 0 {
			item.Expires = 0
			item.Completed = true
			item.Step = domain.StepCancelled
			if err := t.PutFlow(item); err != nil {
				return out, err
			}
			out.Changed++
		}
		out.Scanned++
		out.After = row.ID
	}
	return out, nil
}

func (p *platformTx) RecoveryManagementSessions(after string, limit int) (domain.RecoveryBatch, error) {
	var out domain.RecoveryBatch
	if !p.write || p.app != "" {
		return out, domain.ErrForbidden
	}
	if limit < 1 || limit > ports.MaxRecoveryPage {
		return out, domain.ErrInvalid
	}
	rows, err := p.entities().ManagementSession.Query().Where(managementsession.IDGT(after)).
		Order(ent.Asc(managementsession.FieldID)).Limit(limit).ForUpdate().All(p.ctx)
	if err != nil {
		return out, classify(err)
	}
	for _, row := range rows {
		item, err := p.decodeManagementSession(row)
		if err != nil {
			return out, err
		}
		if !item.Revoked {
			item.Revoked = true
			if err := p.PutManagementSession(item); err != nil {
				return out, err
			}
			out.Changed++
		}
		out.Scanned++
		out.After = row.ID
	}
	return out, nil
}
