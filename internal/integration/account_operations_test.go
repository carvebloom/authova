package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/carvebloom/authova/internal/secure"
)

func TestAccountOperations(t *testing.T) {
	organizationDatabases(t, func(t *testing.T, f *fixture) {
		ctx := context.Background()
		id := f.user1.ID
		call := func(query string, body any, want int) map[string]any {
			t.Helper()
			raw, _ := json.Marshal(body)
			method := "GET"
			if body != nil {
				method = "POST"
			}
			req, _ := http.NewRequest(method, f.server.URL+"/api/v1/apps/"+f.app1.ID+"/operations"+query, bytes.NewReader(raw))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+f.operatorToken)
			resp, e := f.http.Do(req)
			if e != nil {
				t.Fatal("request failed")
			}
			defer resp.Body.Close()
			if resp.StatusCode != want {
				t.Fatalf("status %d want %d", resp.StatusCode, want)
			}
			data, e := io.ReadAll(resp.Body)
			var v map[string]any
			if e != nil || json.Unmarshal(data, &v) != nil || bytes.Contains(data, []byte(f.user1.Email)) || bytes.Contains(data, []byte(f.user1.PasswordHash)) {
				t.Fatal("unsafe response")
			}
			return v
		}
		projects := call("?view=projects&user="+id, nil, 200)
		if projects["user"] != id || projects["next"] != "" || len(projects["items"].([]any)) != 0 {
			t.Fatal("unexpected project page")
		}
		call("?view=projects&user="+id+"&cursor=bad", nil, 400)
		code, v := f.code()
		st, tokens := f.exchange(code, v)
		if st != 200 || !f.active(tokens.Access) {
			t.Fatal("login")
		}
		for _, n := range []string{"7", "30", "90"} {
			r := call("?view=summary&days="+n, nil, 200)
			if r["total"] != float64(1) || r["dau"] != float64(1) || r["sessions"] != float64(1) {
				t.Fatal("aggregate mismatch")
			}
		}
		{
			// Equal timestamps must not skip accounts at page boundaries. A second
			// app is already populated with the same email by the fixture.
			stamp := time.Now().UTC().Truncate(time.Second)
			seed := func(tx ports.AppTx) error {
				for i := 0; i < 45; i++ {
					u := domain.User{ID: application.ID(), AppID: f.app1.ID, CreatedAt: stamp, Status: "active", Epoch: 1, Risk: true}
					if err := tx.CreateUser(u, "", ""); err != nil {
						return err
					}
				}
				return nil
			}
			sentinel := errors.New("abort projection")
			if err := f.store.App(ctx, f.scope1, true, func(tx ports.AppTx) error {
				if err := seed(tx); err != nil {
					return err
				}
				return sentinel
			}); !errors.Is(err, sentinel) {
				t.Fatal("rollback fixture", err)
			}
			if call("?view=summary&days=7", nil, 200)["total"] != float64(1) {
				t.Fatal("rolled back totals leaked")
			}
			if err := f.store.App(ctx, f.scope1, true, seed); err != nil {
				t.Fatal(err)
			}
			path := "?view=users&status=risk&limit=20"
			var cursor, prev string
			for _, n := range []int{20, 20, 5} {
				page := call(path+"&cursor="+url.QueryEscape(cursor), nil, 200)
				rows := page["items"].([]any)
				if len(rows) != n {
					t.Fatal("missing users")
				}
				for _, row := range rows {
					id := row.(map[string]any)["id"].(string)
					if prev != "" && prev <= id {
						t.Fatal("unordered or duplicate account")
					}
					prev = id
				}
				cursor = page["next"].(string)
			}
			if cursor != "" || len(call("?view=users&status=appeal", nil, 200)["items"].([]any)) != 0 {
				t.Fatal("invalid empty range")
			}
			for _, bad := range []string{"limit=101", "limit=0", "status=other", "cursor=bad", "from=2030-01-01&to=2020-01-01"} {
				call("?view=users&"+bad, nil, 400)
			}
			totals := call("?view=summary&days=90", nil, 200)
			if totals["total"] != float64(46) || totals["flagged"] != float64(45) || totals["mau"] != float64(1) {
				t.Fatal("counter isolation")
			}
		}
		exerciseGovernance(t, f, call)
		if e := f.store.VerifyOperations(ctx, f.app1.ID); e != nil {
			t.Fatal("projection consistency", e)
		}
		policyURL := "?view=sessions"
		settings := call(policyURL, nil, 200)
		limit := map[string]any{"reason": "test concurrent sign-in", "limit": 1, "overflow": "oldest", "hours": 2, "version": settings["version"]}
		call(policyURL, limit, 200)
		call(policyURL, limit, 409)
		got := call(policyURL, nil, 200)
		if got["policy"].(map[string]any)["limit"] != float64(1) {
			t.Fatal("policy lost")
		}
		limit["hours"] = 721
		call(policyURL, limit, 400)
		code, v = f.code()
		st, newTokens := f.exchange(code, v)
		if st != 200 || f.active(tokens.Access) || !f.active(newTokens.Access) {
			t.Fatal("session replacement")
		}
		tokens = newTokens
		devices := call("?view=devices&user="+id, nil, 200)["items"].([]any)
		if len(devices) != 2 || devices[1].(map[string]any)["valid"] != false || devices[1].(map[string]any)["status"] != "revoked" {
			t.Fatal("old device")
		}
		latest := devices[0].(map[string]any)
		for _, key := range []string{"handle_digest", "user_id", "epoch", "ended"} {
			if _, found := latest[key]; found {
				t.Fatalf("unexpected device field %s", key)
			}
		}
		call("?view=devices&user="+id+"&cursor=00000000000000000000000000000000", nil, 400)
		older := call("?view=devices&user="+id+"&cursor="+latest["id"].(string), nil, 200)["items"].([]any)
		if len(older) != 1 || older[0].(map[string]any)["id"] != devices[1].(map[string]any)["id"] {
			t.Fatal("device cursor repeated or skipped a session")
		}
		expiry, _ := time.Parse(time.RFC3339Nano, latest["expires"].(string))
		created, _ := time.Parse(time.RFC3339Nano, latest["created"].(string))
		if latest["last_grant"] == nil || latest["valid"] != true || expiry.Sub(created) != 2*time.Hour || call("?view=detail&user="+id, nil, 200)["active_count"] != float64(1) {
			t.Fatal("device metadata")
		}
		if e := f.store.App(ctx, f.scope1, true, func(tx ports.AppTx) error {
			u, err := tx.User(id, true)
			if err != nil {
				return err
			}
			if _, err = tx.ApplySessionLimit(id, u.Epoch, time.Now().Unix(), domain.SessionPolicy{Limit: 1, Hours: 2, Overflow: "reject"}); !errors.Is(err, domain.ErrForbidden) {
				return domain.ErrConflict
			}
			return nil
		}); e != nil || !f.active(tokens.Access) {
			t.Fatal("reject must retain existing session")
		}
		history := "?view=history&user=" + id + "&days=7&kind="
		exits := call(history+"exit", nil, 200)["items"].([]any)
		if len(exits) != 1 || exits[0].(map[string]any)["action"] != "session.limit" {
			t.Fatal("replacement missing")
		}
		if len(call(history+"success", nil, 200)["items"].([]any)) != 2 {
			t.Fatal("login history")
		}
		if err := f.store.App(ctx, f.scope1, true, func(tx ports.AppTx) error {
			stamp := time.Now().UTC()
			for i := 0; i < 24; i++ {
				if err := tx.Audit(domain.Audit{AppID: f.app1.ID, ID: application.ID(), ActorID: "synthetic", RelatedUser: id, Action: "session.revoke", SubjectID: application.ID(), CreatedAt: stamp}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal("audit fixture")
		}
		first := call(history+"exit", nil, 200)
		second := call(history+"exit&cursor="+url.QueryEscape(first["next"].(string)), nil, 200)
		seen := map[string]bool{}
		for _, page := range []map[string]any{first, second} {
			for _, item := range page["items"].([]any) {
				seen[item.(map[string]any)["id"].(string)] = true
			}
		}
		if len(first["items"].([]any)) != 20 || len(second["items"].([]any)) != 5 || len(seen) != 25 {
			t.Fatal("unstable audit paging")
		}
		call(history+"unknown", nil, 400)
		call(history+"all&cursor=bad", nil, 400)
		call("?view=devices&user="+f.user2.ID, nil, 404)
		target := application.UserTarget{ID: id, Epoch: 1}
		cmd := application.UserCommand{Action: "disable", Targets: []application.UserTarget{target}, Reason: "synthetic moderation", Until: time.Now().Unix() + 60}
		cmd.Targets = append(cmd.Targets, application.UserTarget{ID: "zzzz", Epoch: 1})
		call("", cmd, 404)
		if !f.active(tokens.Access) {
			t.Fatal("partial batch")
		}
		cmd.Targets = cmd.Targets[:1]
		call("", cmd, 200)
		call("", cmd, 409)
		if f.active(tokens.Access) {
			t.Fatal("session survived")
		}
		if len(call("?view=users&status=disabled", nil, 200)["items"].([]any)) != 1 {
			t.Fatal("filter")
		}
		auth := oauth2.Config{ClientID: f.client.ClientID, RedirectURL: f.server.URL + "/test-callback", Scopes: []string{"openid"}, Endpoint: oauth2.Endpoint{AuthURL: f.app1.Issuer + "/authorize"}}
		newFlow := func() (string, string) {
			return teamPage(t, f, auth.AuthCodeURL("test-state", oauth2.SetAuthURLParam("nonce", "test-login"), oauth2.S256ChallengeOption(oauth2.GenerateVerifier())), 200)
		}
		flow, csrf := newFlow()
		for _, pw := range []string{"invalid", password} {
			status, _ := f.post(flow+"/appeal", url.Values{"_csrf": {csrf}, "email": {f.user1.Email}, "password": {pw}, "reason": {"review requested"}}, false)
			if status != 200 {
				t.Fatalf("review %d", status)
			}
			if pw != password && call("?view=detail&user="+id, nil, 200)["appeal"] != false {
				t.Fatal("unverified appeal")
			}
		}
		detail := call("?view=detail&user="+id, nil, 200)
		if detail["appeal"] != true || detail["until"] != float64(cmd.Until) {
			t.Fatal("case mismatch")
		}
		checkPhoneReview(t, f, flow, csrf)
		cmd.Action = "enable"
		cmd.Until = 0
		cmd.Targets[0].Epoch = 2
		call("", cmd, 409)
		cmd.Targets[0].Revision = 1
		call("", cmd, 200)
		if f.active(tokens.Access) {
			t.Fatal("revived stale token")
		}
		cmd.Action = "flag"
		cmd.Targets[0].Epoch = 3
		call("", cmd, 200)
		cmd.Action = "reset_password"
		cmd.Targets[0].Revision = 2
		call("", cmd, 200)
		flow, csrf = newFlow()
		for _, pw := range []string{"wrong", password} {
			status, _ := f.post(flow+"/password", url.Values{"_csrf": {csrf}, "kind": {"email"}, "identifier": {f.user1.Email}, "password": {pw}}, false)
			if status == 200 || status >= 500 {
				t.Fatalf("reset restriction %d", status)
			}
		}
		if call("?view=detail&user="+id, nil, 200)["failures"] != float64(1) {
			t.Fatal("password telemetry")
		}
		// Exercise the actual scheduler against an isolated database. Only the
		// scheduler sees a clock beyond the deadline.
		cmd.Action = "disable"
		cmd.Targets[0] = application.UserTarget{ID: id, Epoch: 4, Revision: 3}
		cmd.Until = time.Now().Unix() + 60
		call("", cmd, 200)
		worker := &application.Service{Store: f.store}
		application.WithClock(func() time.Time { return time.Unix(cmd.Until+1, 0) })(worker)
		run, cancel := context.WithTimeout(ctx, 5*time.Second)
		done := make(chan struct{})
		go func() { defer close(done); worker.Accounts().RunBanExpiry(run) }()
		defer func() { cancel(); <-done }()
		for {
			account := call("?view=detail&user="+id, nil, 200)
			if account["status"] == "active" {
				if account["epoch"] != float64(6) || account["until"] != float64(0) || f.active(tokens.Access) {
					t.Fatal("unsafe unlock")
				}
				break
			}
			select {
			case <-run.Done():
				t.Fatal("scheduled unlock missing")
			case <-time.After(50 * time.Millisecond):
			}
		}
		cancel()
		<-done
		if err := f.store.App(ctx, f.scope1, true, func(tx ports.AppTx) error {
			u, e := tx.User(id, true)
			if e != nil || !u.Risk || !u.ResetRequired {
				return domain.ErrConflict
			}
			u.Status = "deleted"
			if e = tx.PutUser(u); e != nil {
				return e
			}
			if !errors.Is(f.service.Accounts().DisableUser(tx, "actor", u.AppID, u.ID, "test"), domain.ErrConflict) {
				t.Fatal("deleted account became restorable")
			}
			return nil
		}); err != nil {
			t.Fatal("lifecycle")
		}
	})
}

func exerciseGovernance(t *testing.T, f *fixture, call func(string, any, int) map[string]any) {
	ctx := context.Background()
	search := "?view=audit&action=session.create&actor="
	if len(call(search+f.user1.ID, nil, 200)["items"].([]any)) != 1 || len(call(search+f.user2.ID, nil, 200)["items"].([]any)) != 0 {
		t.Fatal("audit isolation")
	}
	call("?view=audit&action=*bad", nil, 400)
	call("?view=audit&from=2025-02-30", nil, 400)
	rule := "?view=rule"
	change := func(profile string, revision int, want int) {
		call(rule, map[string]any{"profile": profile, "revision": revision, "reason": "test settings"}, want)
	}
	change("strict", 0, 200)
	change("default", 0, 409)
	if call("?view=access", nil, 200)["direct"] != false || call(rule, nil, 200)["profile"] != "strict" {
		t.Fatal("policy lost")
	}
	work := "?view=work"
	job := func(action string, id any, revision, want int) map[string]any {
		return call(work, map[string]any{"action": action, "id": id, "revision": revision, "reason": "test job", "days": 7}, want)
	}
	exp := job("export", "", 0, 200)
	job("pause", exp["id"], 1, 200)
	job("resume", exp["id"], 1, 409)
	process := func() {
		if e := f.service.Reporting().ProcessReports(ctx, f.scope1); e != nil {
			t.Fatal("report worker", e)
		}
	}
	process()
	job("resume", exp["id"], 2, 200)
	process()
	process()
	report := call(work, nil, 200)["items"].([]any)[0].(map[string]any)
	if call(work+"&id="+report["id"].(string), nil, 200)["rows"] != float64(46) {
		t.Fatal("direct report")
	}
	call(work+"&id=invalid", nil, 400)
	if report["state"] != "completed" || report["rows"] != float64(46) {
		t.Fatal("report counts")
	}
	id := call("?view=users&status=risk", nil, 200)["items"].([]any)[0].(map[string]any)["id"].(string)
	c := application.UserCommand{Action: "disable", Reason: "test review", Targets: []application.UserTarget{{ID: id, Epoch: 1}}}
	first := call("", c, 200)
	if first["changed"] != float64(0) || first["pending"] == nil {
		t.Fatal("review not pending")
	}
	job("approve", first["pending"], 1, 403)
	job("cancel", first["pending"], 1, 200)
	pending := call("", c, 200)["pending"]
	reviewer := domain.Operator{ID: application.ID(), Email: application.ID() + "@example.test", Status: "active", Role: "owner", Password: f.user1.PasswordHash, TOTP: secure.NewTOTP()}
	if e := f.store.Platform(ctx, true, func(p ports.PlatformTx) error { return p.PutOperator(reviewer) }); e != nil {
		t.Fatal("add second reviewer")
	}
	token, _, _, e := f.service.Platform().LoginOperator(ctx, reviewer.Email, password, secure.TOTP(reviewer.TOTP, time.Now().Unix()/30))
	if e != nil {
		t.Fatal("reviewer login")
	}
	firstToken := f.operatorToken
	f.operatorToken = token
	job("approve", pending, 1, 200)
	job("approve", pending, 1, 409)
	if len(call("?view=audit&action=user.disable&subject="+id, nil, 200)["items"].([]any)) != 1 {
		t.Fatal("approval effect count")
	}
	f.operatorToken = firstToken
	change("default", 1, 200)
	call("", application.UserCommand{Action: "enable", Reason: "restore synthetic target", Targets: []application.UserTarget{{ID: id, Epoch: 2}}}, 200)
	testQueueIsolation(t, f)
}

func testQueueIsolation(t *testing.T, f *fixture) {
	mine, other := application.ID(), application.ID()
	if err := f.store.App(context.Background(), f.scope1, true, func(tx ports.AppTx) error {
		now := time.Now().Unix()
		for i := 0; i < 25; i++ {
			w := application.JobInfo{ID: fmt.Sprintf("f0000000-0000-4000-8000-%012d", i), Revision: 1, State: "queued", Kind: "export", Maker: other, Platform: true, Expires: now + 600}
			if i == 0 {
				w.Maker = mine
			}
			if i > 1 {
				w.State = "completed"
			}
			b, err := json.Marshal(w)
			if err != nil {
				return err
			}
			if err = tx.SaveWork(ports.Work{ID: w.ID, Kind: w.Kind, State: w.State, Expires: w.Expires, Payload: b}); err != nil {
				return err
			}
		}
		a := domain.Operator{ID: mine, Role: "admin"}
		page, err := f.service.Accounts().Jobs(tx, a, "")
		if err != nil {
			return err
		}
		if len(page.Items) != 1 || page.Next != "" || page.Items[0].Maker != mine {
			return errors.New("maker filtering must precede limit")
		}
		if _, err = f.service.Accounts().CompletedReport(tx, a, "f0000000-0000-4000-8000-000000000002"); !errors.Is(err, domain.ErrNotFound) {
			return errors.New("other manager report visible")
		}
		first, err := tx.NextWork(time.Now())
		if err != nil {
			return err
		}
		if err = tx.DeferWork(first.ID, first.Revision+1, time.Now().Add(time.Minute).UnixMicro()); !errors.Is(err, domain.ErrConflict) {
			return errors.New("stale scheduler CAS")
		}
		if err = tx.DeferWork(first.ID, first.Revision, time.Now().Add(time.Minute).UnixMicro()); err != nil {
			return err
		}
		next, err := tx.NextWork(time.Now())
		if err != nil {
			return err
		}
		if next.ID == first.ID {
			return errors.New("deferred work blocked second report")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func checkPhoneReview(t *testing.T, f *fixture, flow, csrf string) {
	t.Helper()
	const number = "+12025550182"
	u := domain.User{ID: application.ID(), AppID: f.app1.ID, Phone: number, Status: "disabled", PasswordHash: f.user1.PasswordHash, Epoch: 1, CreatedAt: time.Now()}
	if u.PasswordHash == "" {
		t.Fatal("missing fixture password hash")
	}
	err := f.store.App(context.Background(), f.scope1, true, func(tx ports.AppTx) error {
		return tx.CreateUser(u, "phone", f.service.Digest(u.AppID, "identifier:phone", number))
	})
	if err != nil {
		t.Fatal(err)
	}
	status, _ := f.post(flow+"/appeal", url.Values{"_csrf": {csrf}, "identifier": {number}, "password": {password}, "reason": {"phone review"}}, false)
	if status != 200 {
		t.Fatalf("phone review status %d", status)
	}
	err = f.store.App(context.Background(), f.scope1, false, func(tx ports.AppTx) error {
		cur, e := tx.User(u.ID, false)
		if e != nil {
			return e
		}
		if cur.Appeal != "phone review" || cur.Status != "disabled" || cur.Epoch != u.Epoch {
			return errors.New("review changed account or not recorded")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
