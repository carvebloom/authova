package application

import (
	"errors"
	"slices"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
)

type loginProviderProbe struct {
	loginReader
	bindings []domain.ExternalBinding
	lookups  int
	calls    int
	got      []string
	active   bool
	failed   error
}

func (p *loginProviderProbe) ExternalBindings(string) ([]domain.ExternalBinding, error) {
	p.lookups++
	return p.bindings, nil
}
func (p *loginProviderProbe) HasActiveConnection(ids []string) (bool, error) {
	p.calls++
	p.got = ids
	return p.active, p.failed
}
func TestRemainingLoginBatch(t *testing.T) {
	scope, _ := domain.AppScope("app")
	app := domain.App{ID: scope.ID(), Status: "active"}
	user := domain.User{ID: "user", Status: "active"}
	bindings := []domain.ExternalBinding{{ConnectionID: "removed", Count: 1}, {ConnectionID: "empty"}, {ConnectionID: "first", Count: 1}, {ConnectionID: "second", Count: 2}}
	for _, failure := range []error{nil, domain.ErrUnavailable} {
		probe := &loginProviderProbe{active: failure == nil, failed: failure}
		valid, err := hasUsableLogin(nil, probe, scope, app, user, loginExclusion{connectionID: "removed", bindings: bindings}, false, false)
		if !errors.Is(err, failure) || valid != (failure == nil) || probe.lookups != 0 || probe.calls != 1 || !slices.Equal(probe.got, []string{"first", "second"}) {
			t.Fatal("preloaded identities were not checked as one bounded set")
		}
	}
	p := &loginProviderProbe{bindings: bindings}
	valid, err := hasUsableLogin(nil, p, scope, app, user, loginExclusion{passkeyID: "key"}, false, false)
	if valid || err != nil || p.lookups != 1 || p.calls != 1 {
		t.Fatal("inactive providers must not permit removal")
	}
	p = &loginProviderProbe{}
	valid, err = hasUsableLogin(nil, p, scope, app, user, loginExclusion{connectionID: "removed", bindings: bindings[:2]}, false, false)
	if valid || err != nil || p.calls != 0 || p.lookups != 0 {
		t.Fatal("removing last binding")
	}
}
