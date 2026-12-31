package protocol

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	jose "github.com/go-jose/go-jose/v4"
)

type profileFacts struct {
	ports.AppTx
	signing domain.SigningKey
}

func (t profileFacts) CurrentSigningKey() (domain.SigningKey, error) { return t.signing, nil }
func (t profileFacts) Keys() ([]domain.SigningKey, error)            { return t.VerificationKeys() }
func (t profileFacts) VerificationKeys() ([]domain.SigningKey, error) {
	return []domain.SigningKey{t.signing}, nil
}
func (t profileFacts) Client(string) (domain.Client, error) {
	return domain.Client{ClientID: "client"}, nil
}
func signedProfileFixture(tb testing.TB, jti any) (context.Context, *Provider, []byte) {
	tb.Helper()
	key, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		tb.Fatal(e)
	}
	tx := profileFacts{signing: domain.SigningKey{ID: "key", AppID: "app", Private: x509.MarshalPKCS1PrivateKey(key), Current: true}}
	ctx := WithTransaction(context.Background(), tx, domain.App{ID: "app"}, "client", "")
	req(ctx).recordIssued(domain.Token{ID: "token", ClientID: "client", Audiences: []string{"urn:api"}})
	signer, e := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if e != nil {
		tb.Fatal(e)
	}
	raw, _ := json.Marshal(map[string]any{"jti": jti, "aud": []string{"client"}})
	j, e := signer.Sign(raw)
	if e != nil {
		tb.Fatal(e)
	}
	signed, e := j.CompactSerialize()
	if e != nil {
		tb.Fatal(e)
	}
	response, _ := json.Marshal(map[string]any{"access_token": signed, "id_token": signed, "token_type": "Bearer"})
	return ctx, &Provider{storage: &Storage{}}, response
}
func TestSignedTokenWithoutStringIDFailsClosed(t *testing.T) {
	ctx, p, response := signedProfileFixture(t, 123)
	rec := httptest.NewRecorder()
	rec.Body.Write(response)
	if e := p.profile(ctx, rec); e == nil {
		t.Fatal("non-string token ID accepted")
	}
}

func TestSignedTokenProfileForOrdinaryClient(t *testing.T) {
	ctx, p, response := signedProfileFixture(t, "token")
	rec := httptest.NewRecorder()
	rec.Body.Write(response)
	if err := p.profile(ctx, rec); err != nil {
		t.Fatal(err)
	}
	var result map[string]string
	if json.Unmarshal(rec.Body.Bytes(), &result) != nil || result["access_token"] == "" || result["id_token"] == "" || result["access_token"] == result["id_token"] {
		t.Fatal("missing rewritten token pair")
	}
}

// CPU/allocation microbenchmark of the real profile path. Store facts are fixed;
// this excludes SQL, engine issuance, HTTP and concurrency: never a capacity gate.
func BenchmarkTokenProfileCPU(b *testing.B) {
	ctx, p, response := signedProfileFixture(b, "token")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req(ctx).signer = nil
		rec := httptest.NewRecorder()
		rec.Body.Write(response)
		if e := p.profile(ctx, rec); e != nil {
			b.Fatal(e)
		}
	}
}

// Guard allocations, not wall time, so scheduling noise does not fail CI.
func TestOrdinaryTokenProfileAllocations(t *testing.T) {
	ctx, p, response := signedProfileFixture(t, "token")
	n := testing.AllocsPerRun(10, func() {
		req(ctx).signer = nil
		rec := httptest.NewRecorder()
		rec.Body.Write(response)
		if e := p.profile(ctx, rec); e != nil {
			t.Fatal(e)
		}
	})
	t.Logf("%.0f allocations per profile", n)
	if n > 700 {
		t.Fatalf("allocation budget exceeded: %.0f > 700", n)
	}
}

func TestSignerRechecksCurrentKeyWithinRequest(t *testing.T) {
	base, p, _ := signedProfileFixture(t, "token")
	facts := req(base).Tx.(profileFacts)
	original := facts.signing
	ctx := WithTransaction(t.Context(), &facts, req(base).App, "client", "")
	first, err := p.storage.SigningKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.storage.SigningKey(ctx)
	if err != nil || first.Key() != second.Key() {
		t.Fatal("unchanged signer parsed twice")
	}
	for _, change := range []func(*domain.SigningKey){
		func(k *domain.SigningKey) { k.Current = false },
		func(k *domain.SigningKey) { k.RevokedAt = 1 },
		func(k *domain.SigningKey) { k.AppID = "other" },
		func(k *domain.SigningKey) { k.Private = []byte("invalid") },
	} {
		facts.signing = original
		req(ctx).Failure = nil
		change(&facts.signing)
		if k, err := p.storage.SigningKey(ctx); err == nil || k != nil || TransactionFailure(ctx) == nil {
			t.Fatal("stale signer accepted")
		}
	}
	facts.signing = original
	next := WithTransaction(t.Context(), &facts, req(base).App, "client", "")
	fresh, err := p.storage.SigningKey(next)
	if err != nil || fresh.Key() == first.Key() {
		t.Fatal("signer shared by independent transactions")
	}
}

// BenchmarkSignerPair isolates two key lookups during one token response.
// Both variants recheck the same storage facts. Neither includes DB or signing.
func BenchmarkSignerPair(b *testing.B) {
	ctx, p, _ := signedProfileFixture(b, "token")
	for _, mode := range []string{"parse-each", "request-reuse"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				req(ctx).signer = nil
				if _, err := p.storage.SigningKey(ctx); err != nil {
					b.Fatal(err)
				}
				if mode == "parse-each" {
					req(ctx).signer = nil
				}
				if _, err := p.storage.SigningKey(ctx); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestProfileBoundToCompletedIssuance(t *testing.T) {
	ctx, p, body := signedProfileFixture(t, "token")
	for name, receipt := range map[string]*issuedProfile{
		"no insert":         nil,
		"different token":   {id: "other", client: "client"},
		"different client":  {id: "token", client: "other"},
		"different binding": {id: "token", client: "client", binding: &domain.AgentTokenBinding{TokenID: "other"}},
	} {
		t.Run(name, func(t *testing.T) {
			req(ctx).issued = receipt
			rec := httptest.NewRecorder()
			rec.Body.Write(body)
			if p.profile(ctx, rec) == nil {
				t.Fatal("signed response escaped its transaction")
			}
		})
	}
}

func TestIssuedProfileCopiesMutableInputs(t *testing.T) {
	r := &requestContext{AgentBinding: &domain.AgentTokenBinding{TokenID: "token"}}
	tok := domain.Token{ID: "token", ClientID: "client", Audiences: []string{"api"}}
	r.recordIssued(tok)
	tok.Audiences[0] = "mutated"
	r.AgentBinding.TokenID = "other"
	if r.issued.audiences[0] != "api" || r.issued.binding.TokenID != "token" {
		t.Fatal("issued claims aliased mutable inputs")
	}
}
