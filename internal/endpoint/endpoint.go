package endpoint

import (
	"net/url"
	"strconv"
	"strings"
)

// Parse checks the common shape of configured HTTP endpoints. Callers
// impose their own path and development-mode policy. Dial checks still apply.
func Parse(raw string) (*url.URL, bool) {
	u, ok := parseHTTP(raw)
	if !ok || u.RawQuery != "" || u.ForceQuery {
		return nil, false
	}
	return u, true
}

// ValidRedirect preserves registered query parameters verbatim. Fragments
// are forbidden, and development HTTP is restricted to local callbacks.
func ValidRedirect(raw string, development bool) bool {
	u, ok := parseHTTP(raw)
	return ok && (u.Scheme == "https" || (development && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")))
}

func parseHTTP(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") || strings.HasSuffix(u.Host, ":") {
		return nil, false
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return nil, false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, false
		}
	}
	return u, true
}

// ValidOrigin permits plain HTTP only in development and excludes all paths.
func ValidOrigin(raw string, development bool) bool {
	u, ok := Parse(raw)
	return ok && u.Path == "" && (development || u.Scheme == "https")
}
