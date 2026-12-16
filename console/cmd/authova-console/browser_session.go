package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/valkey-io/valkey-go"
	"net/http"
	"time"

	"github.com/carvebloom/authova/console/internal/diagnostic"
)

func random() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func (b *bff) crypt(data []byte, seal bool) ([]byte, error) {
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
		return g.Seal(n, n, data, []byte("authova-console-session:v1")), nil
	}
	if len(data) < g.NonceSize() {
		return nil, errors.New("invalid session")
	}
	return g.Open(nil, data[:g.NonceSize()], data[g.NonceSize():], []byte("authova-console-session:v1"))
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
