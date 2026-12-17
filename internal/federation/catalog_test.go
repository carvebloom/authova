package federation

import (
	"net/http"
	"slices"
	"testing"
)

func TestCatalogContract(t *testing.T) {
	kinds := []string{"oidc", "github", "wechat", "qq", "alipay"}
	issuers := []string{"", "https://github.com", "https://open.weixin.qq.com", "https://graph.qq.com", "https://openauth.alipay.com"}
	got := Types()
	if !slices.Equal(got, kinds) {
		t.Fatalf("types %v", got)
	}
	got[0] = "mutated"
	if !slices.Equal(Types(), kinds) {
		t.Fatal("caller changed catalog")
	}
	secret := "synthetic"
	for i, k := range kinds {
		if issuer, ok := FixedIssuer(k); !ok || issuer != issuers[i] {
			t.Errorf("issuer for %s", k)
		}
		if provider, err := New(k, &http.Client{}); err != nil || provider == nil {
			t.Errorf("constructor for %s", k)
		}
		if _, err := EncodeCredentials(k, "1234567890123456", &secret, &AlipayCredentials{}); err == nil {
			t.Errorf("mixed credentials accepted for %s", k)
		}
		value, err := EncodeCredentials(k, "client", &secret, nil)
		if (k == "alipay" && err == nil) || (k != "alipay" && (err != nil || value != secret)) {
			t.Errorf("secret contract for %s", k)
		}
	}
	if p, err := New("", &http.Client{}); err != nil {
		t.Fatal(err)
	} else if _, ok := p.(oidcProvider); !ok {
		t.Fatal("empty legacy type must select oidc")
	}
	if _, ok := FixedIssuer("unknown"); ok {
		t.Fatal("unknown issuer")
	}
	if _, err := New("unknown", &http.Client{}); err == nil {
		t.Fatal("unknown provider")
	}
	if _, err := EncodeCredentials("unknown", "client", &secret, nil); err == nil {
		t.Fatal("unknown credential type")
	}
}
