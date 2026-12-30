package transport

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
)

func TestPasswordBackoffOnlyOnKnownRejection(t *testing.T) {
	for _, tc := range []struct {
		action string
		err    error
		hint   string
	}{
		{"password", domain.ErrKDFCapacity, "1"},
		{"register", domain.ErrKDFCapacity, ""},
		{"password", domain.ErrUnavailable, ""},
		{"password", errors.Join(domain.ErrKDFCapacity, domain.ErrCommitUnknown), ""},
	} {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", nil)
		new(Server).renderLoginResult(recorder, req, domain.Scope{}, application.LoginState{}, loginPage{}, "", tc.action, tc.err)
		if recorder.Code != 503 || recorder.Header().Get("Retry-After") != tc.hint {
			t.Errorf("%s %v: unexpected response %d hint %q", tc.action, tc.err, recorder.Code, recorder.Header().Get("Retry-After"))
		}
	}
}
