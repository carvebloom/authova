package protocol

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	jose "github.com/go-jose/go-jose/v4"
)

func TestMalformedSuccessfulTokenResponseIsRejected(t *testing.T) {
	for _, body := range []string{`{"access_token":123}`, `{"access_token":"test","id_token":123}`, `{"access_token":"test","id_token":null}`} {
		record := httptest.NewRecorder()
		record.Body.WriteString(body)
		if err := (&Provider{}).profile(context.Background(), record); err == nil {
			t.Fatal("malformed token response accepted", body)
		}
	}
}

type profileSnapshot struct {
	token domain.Token
	user  domain.User
	epoch int64
}

func (s profileSnapshot) ReadUserinfo(_ context.Context, scope domain.Scope, id string) (domain.Token, domain.User, int64, error) {
	if scope.ID() != "test-app" || id != "token" {
		return domain.Token{}, domain.User{}, 0, domain.ErrNotFound
	}
	return s.token, s.user, s.epoch, nil
}

func TestParsedIntrospectionJWTMustStillVerify(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	app := domain.App{ID: "test-app", Issuer: "https://identity.example/a/test"}
	provider := &Provider{service: &application.Service{}, cache: verificationCache{sets: map[string]verificationSet{app.ID + ":1": {expires: time.Now().Add(time.Minute), keys: map[string]verificationKey{"key": {public: &key.PublicKey, current: true, expires: time.Now().Add(time.Minute)}}}}}}
	ctx := WithTransaction(context.Background(), nil, app, "", "")
	payload := map[string]any{"iss": app.Issuer, "sub": "user", "client_id": "client", "jti": "token", "sid": "session", "aud": []string{"api"}, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(), "principal_type": "user", "scope": "openid api.read"}
	sign := func(typ string) string {
		t.Helper()
		signer, e := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType(jose.ContentType(typ)).WithHeader("kid", "key"))
		if e != nil {
			t.Fatal(e)
		}
		body, _ := json.Marshal(payload)
		signed, e := signer.Sign(body)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := signed.CompactSerialize()
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	// Exercise the same token through the transaction and public-key cache.
	req(ctx).Tx = publishedKeys{rows: []domain.SigningKey{{ID: "key", Current: true, Private: x509.MarshalPKCS1PrivateKey(key)}}}
	verify := func(raw string) error {
		t.Helper()
		_, direct := provider.verify(ctx, raw)
		parsed, e := parseAccessToken(raw)
		if e == nil {
			_, e = provider.cachedVerify(ctx, parsed, 1)
		}
		if (e == nil) != (direct == nil) {
			t.Fatal("verification paths disagree")
		}
		return e
	}
	for _, raw := range []string{"", "invalid", strings.Repeat("x", maxAccessTokenBytes+1)} {
		if verify(raw) == nil {
			t.Fatal("invalid encoding accepted")
		}
	}
	valid := sign("at+jwt")
	if err = verify(valid); err != nil {
		t.Fatal("valid signature rejected", err)
	}
	snapshot := profileSnapshot{
		token: domain.Token{ID: "token", Subject: "user", UserID: "user", ClientID: "client", SessionID: "session", Scopes: []string{"openid"}, Expires: payload["exp"].(int64)},
		user:  domain.User{ID: "user", AppID: app.ID, Status: "active"}, epoch: 1,
	}
	req(ctx).Userinfo = snapshot
	if info, e := provider.readUserinfo(ctx, valid); e != nil || info.Subject != "user" {
		t.Fatal("valid userinfo rejected", e)
	}
	provider.cache.sets[app.ID+":2"] = verificationSet{expires: time.Now().Add(time.Minute)}
	for name, mutate := range map[string]func(*profileSnapshot){
		"epoch":       func(s *profileSnapshot) { s.epoch++ },
		"client":      func(s *profileSnapshot) { s.token.ClientID = "other" },
		"session":     func(s *profileSnapshot) { s.token.SessionID = "other" },
		"subject":     func(s *profileSnapshot) { s.user.ID = "other" },
		"application": func(s *profileSnapshot) { s.user.AppID = "other" },
		"status":      func(s *profileSnapshot) { s.user.Status = "disabled" },
		"scope":       func(s *profileSnapshot) { s.token.Scopes = nil },
		"revoked":     func(s *profileSnapshot) { s.token.Revoked = true },
		"expiry":      func(s *profileSnapshot) { s.token.Expires++ },
	} {
		bad := snapshot
		mutate(&bad)
		req(ctx).Userinfo = bad
		if _, e := provider.readUserinfo(ctx, valid); e == nil {
			t.Error("accepted stale userinfo", name)
		}
	}
	req(ctx).Userinfo = snapshot
	// Keep the genuine jti/sub/client/sid/expiry, changing only privileges.
	parts := strings.Split(valid, ".")
	payload["scope"] = "openid admin"
	changed, _ := json.Marshal(payload)
	parts[1] = base64.RawURLEncoding.EncodeToString(changed)
	if _, e := provider.readUserinfo(ctx, strings.Join(parts, ".")); e == nil {
		t.Fatal("userinfo accepted altered payload")
	}
	if err = verify(strings.Join(parts, ".")); err == nil {
		t.Fatal("unverified lookup payload trusted")
	}
	payload["scope"] = "openid api.read"
	if err = verify(sign("JWT")); err == nil {
		t.Fatal("ID-token-like typ accepted as access token")
	}
	for _, field := range []string{"sub", "client_id", "jti", "principal_type"} {
		old := payload[field]
		payload[field] = ""
		if err = verify(sign("at+jwt")); err == nil {
			t.Error("missing claim accepted", field)
		}
		payload[field] = old
	}
	old := payload["iss"]
	payload["iss"] = "https://other.example/a/test"
	if err = verify(sign("at+jwt")); err == nil {
		t.Fatal("cross issuer accepted")
	}
	payload["iss"] = old
	payload["exp"] = time.Now().Add(-time.Minute).Unix()
	if err = verify(sign("at+jwt")); err == nil {
		t.Fatal("expired JWT accepted")
	}
	if _, err = provider.cachedVerify(ctx, nil, 1); err == nil {
		t.Fatal("missing parse accepted")
	}
}

// Keep discovery and online verification on the same retirement boundary.
// History may include undecryptable retired keys and must not be enumerated.
type publishedKeys struct {
	ports.AppTx
	rows []domain.SigningKey
}

func (p publishedKeys) VerificationKeys() ([]domain.SigningKey, error) { return p.rows, nil }

func TestPublishedKeyRetirementBoundary(t *testing.T) {
	base, _, _ := signedProfileFixture(t, "token")
	live := req(base).Tx.(profileFacts).signing
	const now = 1780000000
	service := &application.Service{}
	application.WithClock(func() time.Time { return time.Unix(now, 0) })(service)
	s := Storage{Service: service}
	previous := live
	previous.Current = false
	previous.ID = "previous"
	for _, tc := range []struct {
		retired, revoked int64
		want             int
	}{
		{now - 1, 0, 1}, {now, 0, 1}, {now + 1, 0, 2}, {now + 1, now, 1},
	} {
		previous.Retire, previous.RevokedAt = tc.retired, tc.revoked
		ctx := WithTransaction(t.Context(), publishedKeys{rows: []domain.SigningKey{live, previous}}, req(base).App, "", "")
		keys, err := s.KeySet(ctx)
		if err != nil || len(keys) != tc.want {
			t.Fatalf("key selection %d %v", len(keys), err)
		}
	}
}
