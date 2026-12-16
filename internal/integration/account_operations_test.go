package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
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
		go func() { defer close(done); worker.RunBanExpiry(run) }()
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
			if !errors.Is(f.service.DisableUser(tx, "actor", u.AppID, u.ID, "test"), domain.ErrConflict) {
				t.Fatal("deleted account became restorable")
			}
			return nil
		}); err != nil {
			t.Fatal("lifecycle")
		}
	})
}
