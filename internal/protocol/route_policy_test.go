package protocol

import "testing"

func TestRouteTransactionAndMethodPolicy(t *testing.T) {
	for _, tc := range []struct {
		path                     string
		allowed, write, postOnly bool
	}{
		{"/.well-known/openid-configuration", true, false, false},
		{"/keys", true, false, false}, {"/userinfo", true, false, false},
		{"/authorize", true, true, false}, {"/authorize/callback", true, true, false},
		{"/oauth/token", true, true, true}, {"/revoke", true, true, true},
		{"/oauth/introspect", true, false, true}, {"/oauth/token/", false, false, false},
		{"/authorize/other", false, false, false}, {"", false, false, false},
	} {
		route, ok := protocolRoute(tc.path)
		if ok != tc.allowed || route.write != tc.write || route.postOnly != tc.postOnly {
			t.Errorf("unexpected route policy for %q: %v %v", tc.path, route, ok)
		}
	}
}
