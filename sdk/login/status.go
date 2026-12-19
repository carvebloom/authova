package login

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// StatusCheck retains the access token only inside a server-side closure.
// A caller must refuse protected requests on false OR any error.
type StatusCheck func(context.Context) (bool, error)

var ErrStatus = errors.New("unable to check Authova status")

// FinishWithStatus requires a confidential client with introspection rights
// for its resource. Like Finish, it consumes the callback exactly once.
func (c *Client) FinishWithStatus(ctx context.Context, r *http.Request) (Identity, StatusCheck, error) {
	var check StatusCheck
	id, e := c.finish(ctx, r, &check)
	return id, check, e
}
func (c *Client) statusCheck(token string, expires time.Time) StatusCheck {
	return func(ctx context.Context) (bool, error) {
		if !time.Now().Before(expires) {
			return false, nil
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.issuer+"/oauth/introspect", strings.NewReader(url.Values{"token": {token}}.Encode()))
		if err != nil {
			return false, ErrStatus
		}
		req.SetBasicAuth(url.QueryEscape(c.oauth.ClientID), url.QueryEscape(c.oauth.ClientSecret))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return false, ErrStatus
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return false, ErrStatus
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
		var result struct {
			Active *bool `json:"active"`
		}
		if err != nil || len(data) > 65536 || json.Unmarshal(data, &result) != nil || result.Active == nil {
			return false, ErrStatus
		}
		return *result.Active && time.Now().Before(expires), nil
	}
}

// Watch blocks until cancellation, the first inactive result or a transport
// failure. Inactive includes expiration. Never cache or extend a previous allow.
func (check StatusCheck) Watch(ctx context.Context, interval time.Duration, onInactive func()) error {
	if check == nil || interval < time.Second || onInactive == nil {
		return ErrConfig
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		active, e := check(ctx)
		if e != nil {
			return e
		}
		if !active {
			onInactive()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}
