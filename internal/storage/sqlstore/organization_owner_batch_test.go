package sqlstore

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
)

// Real MySQL boundary: CTE scope/count semantics, transaction rollback and
// competing owner removals. This uses only the existing owned database fixture.
func TestOrganizationOwnerBatchMySQL(t *testing.T) {
	s, _ := outboxFixture(t, "mysql")
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, app := range []string{"realm", "other"} {
		_, err := s.db.ExecContext(ctx, "INSERT INTO apps(id,app_key,slug,name,status,config_version,created_at) VALUES(?,?,?,?,'active',1,0)", app, app, app, app)
		must(err)
		must(s.transaction(ctx, app, true, func(x *tx) error {
			for _, id := range []string{"a", "b", "reserve", "inactive", "ordinary", "former"} {
				u := domain.User{ID: id, AppID: app, Status: "active", Epoch: 1, PasswordHash: "existing", CreatedAt: time.Now().UTC()}
				if id == "inactive" {
					u.Status = "disabled"
				}
				if err := x.CreateUser(u, "", ""); err != nil {
					return err
				}
			}
			return nil
		}))
	}
	must(s.transaction(ctx, "realm", true, func(x *tx) error {
		for _, org := range []string{"main", "sibling", "dormant"} {
			status := "active"
			if org == "dormant" {
				status = "disabled"
			}
			if err := x.exec("INSERT INTO organizations(id,app_id,slug,name,status,config_version) VALUES(?,'realm',?,?,?,1)", org, org, org, status); err != nil {
				return err
			}
		}
		for _, m := range []struct{ id, org, user, role, status string }{
			{"main-a", "main", "a", "owner", "active"},
			{"main-b", "main", "b", "owner", "active"},
			{"main-inactive", "main", "inactive", "owner", "active"},
			{"main-ordinary", "main", "ordinary", "member", "active"},
			{"main-former", "main", "former", "owner", "disabled"},
			{"sibling-a", "sibling", "a", "owner", "active"},
			{"sibling-reserve", "sibling", "reserve", "owner", "active"},
			{"dormant-b", "dormant", "b", "owner", "active"},
		} {
			if err := x.exec("INSERT INTO organization_members(app_id,id,organization_id,user_id,role,status,config_version) VALUES('realm',?,?,?,?,?,1)", m.id, m.org, m.user, m.role, m.status); err != nil {
				return err
			}
		}
		return nil
	}))
	must(s.transaction(ctx, "other", true, func(x *tx) error {
		if err := x.exec("INSERT INTO organizations(id,app_id,slug,name,status,config_version) VALUES('other-org','other','other-org','Other','active',1)"); err != nil {
			return err
		}
		return x.exec("INSERT INTO organization_members(app_id,id,organization_id,user_id,role,status,config_version) VALUES('other','other-a','other-org','a','owner','active',1)")
	}))
	must(s.transaction(ctx, "realm", true, func(x *tx) error {
		memberships, counts, err := x.OrganizationOwnerState([]string{"a", "b", "ordinary", "former"})
		if err != nil {
			return err
		}
		if !slices.Equal(memberships["a"], []string{"main", "sibling"}) || !slices.Equal(memberships["b"], []string{"main"}) || len(memberships["ordinary"]) != 0 || len(memberships["former"]) != 0 || len(counts) != 2 || counts["main"] != 2 || counts["sibling"] != 2 {
			t.Fatal("snapshot crossed a realm or counted an ineffective owner")
		}
		return nil
	}))
	must(s.transaction(ctx, "realm", false, func(x *tx) error {
		_, _, err := x.OrganizationOwnerState([]string{"a"})
		if !errors.Is(err, domain.ErrForbidden) {
			t.Fatal("read transaction supplied mutable owner state", err)
		}
		return nil
	}))

	service := &application.Service{Store: s}
	actor := domain.Operator{ID: "operator", Role: "owner"}
	command := application.UserCommand{Action: "disable", Reason: "batch owner atomicity", Targets: []application.UserTarget{{ID: "b", Epoch: 1}, {ID: "a", Epoch: 1}}}
	run := func(c application.UserCommand) error {
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return s.transaction(runCtx, "realm", true, func(x *tx) error {
			_, err := service.Accounts().SubmitUsers(x, actor, "realm", c)
			return err
		})
	}
	if err := run(command); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("last owners disabled together", err)
	}
	must(s.transaction(ctx, "realm", false, func(x *tx) error {
		for _, id := range []string{"a", "b"} {
			u, err := x.User(id, false)
			if err != nil {
				return err
			}
			if u.Status != "active" || u.Epoch != 1 || u.ReviewVersion != 0 {
				t.Fatal("rejected owner batch partially committed")
			}
		}
		var count int
		if err := x.one("SELECT COUNT(*) FROM audit_events WHERE app_id='realm'").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			t.Fatal("rejected batch committed an audit")
		}
		return nil
	}))
	command.Action = "reset_password"
	must(run(command))
	must(s.transaction(ctx, "realm", false, func(x *tx) error {
		for _, id := range []string{"a", "b"} {
			u, err := x.User(id, false)
			if err != nil {
				return err
			}
			if u.Status != "active" || !u.ResetRequired || u.Epoch != 2 || u.ReviewVersion != 1 {
				t.Fatal("password reset changed effective-owner policy")
			}
		}
		return nil
	}))

	// Both commands start with matching account versions. The actual directory
	// and app owner locks must serialize snapshots: exactly one can commit.
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		go func() {
			<-start
			results <- run(application.UserCommand{Action: "disable", Reason: "competing owner removal", Targets: []application.UserTarget{{ID: id, Epoch: 2, Revision: 1}}})
		}()
	}
	close(start)
	accepted, rejected := 0, 0
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, domain.ErrConflict):
			rejected++
		default:
			t.Fatal("unexpected concurrent decision", err)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatal("competing removals did not preserve a last owner")
	}
	must(s.transaction(ctx, "realm", false, func(x *tx) error {
		count, err := x.ViewOrganization("main").OrganizationOwnerCount()
		if err != nil {
			return err
		}
		if count != 1 {
			t.Fatal("main directory lost its remaining owner")
		}
		return nil
	}))
}
