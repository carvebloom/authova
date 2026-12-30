package transport

import (
	"github.com/carvebloom/authova/internal/application"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOrganizationRoutesAuthenticateBeforeMalformedBody(t *testing.T) {
	api := &Server{Service: new(application.Service)}
	handler := api.protoQueryRouter(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Fatal("organization route bypassed generated binding") }))
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/organizations?limit=bad"},
		{"GET", "/api/v1/organizations?active_only=no"},
		{"POST", "/api/v1/organizations"},
		{"GET", "/api/v1/organizations/org"},
		{"PUT", "/api/v1/organizations/org"},
		{"GET", "/api/v1/organizations/org/members"},
		{"PUT", "/api/v1/organizations/org/members/user"},
		{"GET", "/api/v1/organizations/org/members/user/clients/client"},
		{"PUT", "/api/v1/organizations/org/members/user/clients/client"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"unexpected":"malformed"`))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated org endpoint status %d", w.Code)
			}
		})
	}
}
