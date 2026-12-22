package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/valkey-io/valkey-go"

	"github.com/carvebloom/authova/console/internal/diagnostic"
)

func random() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// Fail closed on generation loss. A lagging promoted replica may still
// contain a deleted session or an already consumed OIDC flow.
func (b *bff) sessionDomain() ([]byte, error) {
	const base = "authova-console-session:v1"
	if b.epochFile == "" {
		return []byte(base), nil
	}
	raw, err := os.ReadFile(b.epochFile)
	if err != nil || len(raw) != 80 {
		return nil, errors.New("session generation unavailable")
	}
	if _, err = hex.DecodeString(string(raw)); err != nil {
		return nil, errors.New("invalid session generation")
	}
	return append([]byte(base+":"), raw...), nil
}

func (b *bff) crypt(data []byte, seal bool) ([]byte, error) {
	domain, e := b.sessionDomain()
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(b.key)
	if e != nil {
		return nil, e
	}
	g, e := cipher.NewGCM(block)
	if e != nil {
		return nil, e
	}
	if seal {
		n := make([]byte, g.NonceSize())
		if _, e = rand.Read(n); e != nil {
			return nil, e
		}
		return g.Seal(n, n, data, domain), nil
	}
	if len(data) < g.NonceSize() {
		return nil, errors.New("invalid session")
	}
	plain, e := g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], domain)
	if e != nil && b.epochFile != "" {
		return nil, errSessionMissing
	}
	return plain, e
}

func (b *bff) load(r *http.Request) (session, string, error) {
	var s session
	c, e := r.Cookie("av_console")
	if e != nil || len(c.Value) != 43 {
		return s, "", errSessionMissing
	}
	raw, e := b.cache.Do(r.Context(), b.cache.B().Get().Key("authova:console:"+c.Value).Build()).AsBytes()
	if e != nil {
		if valkey.IsValkeyNil(e) {
			return s, c.Value, errSessionMissing
		}
		return s, c.Value, diagnostic.Wrap(e, "console", "decode")
	}
	data, e := b.crypt(raw, false)
	if errors.Is(e, errSessionMissing) {
		return s, c.Value, errSessionMissing
	}
	if e != nil {
		return s, c.Value, diagnostic.Wrap(e, "console", "decode")
	}
	e = json.Unmarshal(data, &s)
	if s.Expires.Before(time.Now()) {
		return s, c.Value, errSessionMissing
	}
	return s, c.Value, diagnostic.Wrap(e, "console", "decode")
}

func (b *bff) cookie(w http.ResponseWriter, id string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: "av_console", Value: id, Path: "/", HttpOnly: true, Secure: !b.development, SameSite: http.SameSiteLaxMode, MaxAge: maxAge})
}
