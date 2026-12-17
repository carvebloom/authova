package main

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestCIOIDCPolicyBeforeNetwork(t *testing.T) {
	base := ciOIDCRequest{
		Issuer:      "https://host.docker.internal:43100/a/" + strings.Repeat("a", 32),
		RedirectURI: "https://host.docker.internal:43100/ci/callback",
		ClientID:    "own-ci-client", ClientSecret: "OWN-SYNTHETIC-NOT-REAL-SECRET", Code: "own-code",
		ExpectedState: strings.Repeat("s", 32), CallbackState: strings.Repeat("s", 32), Nonce: "own-nonce",
		Verifier: strings.Repeat("v", 43), ExpectedSubject: "own-private-subject",
		FlowOrigin: 900, StateDeadline: 1200, CodeObserved: 1000, CodeDeadline: 1060,
	}
	if _, err := ciOIDCParameters(base, 1000); err != nil {
		t.Fatal("valid OWN request rejected before network")
	}
	cases := map[string]func(*ciOIDCRequest){
		"foreign-issuer":  func(r *ciOIDCRequest) { r.Issuer = "https://auth.carvebloom.localhost/a/" + strings.Repeat("a", 32) },
		"wrong-callback":  func(r *ciOIDCRequest) { r.RedirectURI = "https://host.docker.internal:43101/ci/callback" },
		"wrong-state":     func(r *ciOIDCRequest) { r.CallbackState = strings.Repeat("x", 32) },
		"state-renewed":   func(r *ciOIDCRequest) { r.StateDeadline = 1201 },
		"code-renewed":    func(r *ciOIDCRequest) { r.CodeDeadline = 1061 },
		"nonfinite":       func(r *ciOIDCRequest) { r.CodeObserved = math.Inf(1) },
		"missing-subject": func(r *ciOIDCRequest) { r.ExpectedSubject = "" },
		"short-verifier":  func(r *ciOIDCRequest) { r.Verifier = "short" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			r := base
			change(&r)
			if _, err := ciOIDCParameters(r, 1000); err == nil {
				t.Fatal("unsafe request accepted")
			}
		})
	}
	if _, err := ciOIDCParameters(base, 1019.999); err != nil {
		t.Fatal("remaining full40 should fit")
	}
	for _, now := range []float64{999, 1020, 1060, math.NaN(), math.Inf(1)} {
		if _, err := ciOIDCParameters(base, now); err == nil {
			t.Fatal("late/future code or insufficient full40 accepted")
		}
	}
}

func TestCIProofInputEnvelope(t *testing.T) {
	req := ciOIDCRequest{Issuer: "fixture", FlowOrigin: 1}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b)
	got, err := readCIOIDCRequest(context.Background(), strings.NewReader(raw))
	if err != nil || got != req {
		t.Fatal("valid request rejected")
	}
	for _, bad := range []string{raw + "{}", raw + strings.Repeat(" ", 32769), `{"issuer":"other",` + raw[1:], strings.Replace(raw, "issuer", "unknown", 1), raw[:len(raw)-1]} {
		if _, err := readCIOIDCRequest(context.Background(), strings.NewReader(bad)); err == nil {
			t.Fatal("malformed proof input accepted")
		}
	}
}

func TestCIProofRequestGuard(t *testing.T) {
	issuer, err := url.Parse("https://host.docker.internal:443/a/fixture")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	transport := guardedCIOIDCTransport(ciRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader("{}")), ContentLength: 2}, nil
	}), issuer, func() error { return nil })
	for _, tc := range []struct {
		method, suffix string
		ok             bool
	}{
		{"GET", "/oauth/token", false}, {"POST", "/oauth/token?extra", false}, {"POST", "/oauth/token", true}, {"POST", "/oauth/token", false}, {"GET", "/keys", true}, {"GET", "/keys", false}, {"GET", "/other", false},
	} {
		r, err := http.NewRequest(tc.method, issuer.String()+tc.suffix, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := transport.RoundTrip(r)
		if resp != nil {
			resp.Body.Close()
		}
		if (err == nil) != tc.ok {
			t.Fatal("unexpected proof request guard decision")
		}
	}
	if calls != 2 {
		t.Fatal("unexpected upstream requests")
	}
}
