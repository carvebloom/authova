package endpoint

import "testing"

func TestParse(t *testing.T) {
	for _, raw := range []string{"https://:443", "https://example.test:", "http://localhost:0", "https://example.test:65536", "https://example.test?", "https://example.test/#", "https://user@example.test", "ftp://example.test", "https://example.test?p=x"} {
		if u, ok := Parse(raw); ok || u != nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{"http://localhost:8080", "https://[::1]:443", "https://example.test/a/%23tenant"} {
		if _, ok := Parse(raw); !ok {
			t.Errorf("rejected %s", raw)
		}
	}
}

func TestValidOrigin(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		dev, ok bool
	}{
		{"https://example.test", false, true}, {"https://example.test/path", true, false}, {"http://localhost:18090", true, true}, {"http://localhost:18090", false, false}, {"https://:443", false, false}, {"https://example.test?", false, false},
	} {
		if ValidOrigin(tc.raw, tc.dev) != tc.ok {
			t.Errorf("origin policy mismatch %s", tc.raw)
		}
	}
}
