package federation

import (
	"net/http"

	"github.com/carvebloom/authova/internal/domain"
)

// One ordered catalog drives discovery, issuer pinning, credentials and construction.
type definition struct {
	kind, issuer string
	build        func(*http.Client) Provider
	credentials  func(string, *string, *AlipayCredentials) (string, error)
}

var catalog = [...]definition{
	{"oidc", "", func(c *http.Client) Provider { return oidcProvider{c} }, sharedSecret},
	{"github", "https://github.com", func(c *http.Client) Provider { return githubProvider{c} }, sharedSecret},
	{"wechat", "https://open.weixin.qq.com", func(c *http.Client) Provider { return wechatProvider{c} }, sharedSecret},
	{"qq", "https://graph.qq.com", func(c *http.Client) Provider { return qqProvider{c} }, sharedSecret},
	{"alipay", "https://openauth.alipay.com", func(c *http.Client) Provider { return alipayProvider{c} }, alipaySecret},
}

func lookup(kind string) (definition, bool) {
	if kind == "" {
		kind = "oidc"
	}
	for _, d := range catalog {
		if d.kind == kind {
			return d, true
		}
	}
	return definition{}, false
}

func Types() []string {
	types := make([]string, 0, len(catalog))
	for _, d := range catalog {
		types = append(types, d.kind)
	}
	return types
}

func FixedIssuer(kind string) (string, bool) {
	d, ok := lookup(kind)
	return d.issuer, ok
}

// EncodeCredentials validates both initial credentials and subsequent rotations.
func EncodeCredentials(kind, clientID string, secret *string, keys *AlipayCredentials) (string, error) {
	d, ok := lookup(kind)
	if !ok {
		return "", domain.ErrInvalid
	}
	return d.credentials(clientID, secret, keys)
}

func sharedSecret(_ string, secret *string, keys *AlipayCredentials) (string, error) {
	if keys != nil || secret == nil || *secret == "" || len(*secret) > 4096 {
		return "", domain.ErrInvalid
	}
	return *secret, nil
}

func alipaySecret(clientID string, secret *string, keys *AlipayCredentials) (string, error) {
	if keys == nil || secret != nil || !ValidAlipayAppID(clientID) {
		return "", domain.ErrInvalid
	}
	encoded, err := EncodeAlipayCredentials(*keys)
	if err != nil {
		return "", domain.ErrInvalid
	}
	return encoded, nil
}
