package application

import (
	"bytes"
	"testing"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

func TestLoginIdentifier(t *testing.T) {
	for _, tc := range []struct{ kind, input, wantKind, want string }{
		{"", " +12025550182 ", "phone", "+12025550182"},
		{"", "+Alias@example.test", "email", "+alias@example.test"},
		{"", "USER@example.test", "email", "user@example.test"},
		{"email", "+12025550182", "email", ""},
		{"phone", "name@example.test", "phone", ""},
		{"", "1234", "email", ""},
	} {
		kind, value, err := ParseIdentifier(tc.kind, tc.input)
		if kind != tc.wantKind || value != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("unexpected %q identifier handling", tc.wantKind)
		}
	}
}

type userLookup struct {
	kind, digest string
	rows         []domain.User
}

func (p *userLookup) FindUser(kind, digest string) (domain.User, error) {
	p.kind, p.digest = kind, digest
	if len(p.rows) == 0 {
		return domain.User{}, domain.ErrNotFound
	}
	return p.rows[0], nil
}
func (p *userLookup) Users(_ string, limit int) ([]domain.User, error) {
	return append([]domain.User(nil), p.rows[:min(limit, len(p.rows))]...), nil
}

func TestManagedUsersMatchesLoginAndMasksContacts(t *testing.T) {
	v, err := secure.NewVault(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{Vault: v}
	p := &userLookup{rows: []domain.User{{ID: "a", Email: "+alias@example.test", Phone: "+12025550182"}, {ID: "b"}}}
	page, err := s.Accounts().ManagedUsers(p, "app", " +Alias@example.test ", "", 1)
	if err != nil || p.kind != "email" || p.digest != s.Digest("app", "identifier:email", "+alias@example.test") {
		t.Fatal("identifier lookup diverged")
	}
	if len(page.Items) != 1 || page.Items[0].Email != "+***@example.test" || page.Items[0].Phone != "***0182" {
		t.Fatal("contact mask")
	}
	list, err := s.Accounts().ManagedUsers(p, "app", "", "", 1)
	if err != nil || len(list.Items) != 1 || list.Items[0].Email != page.Items[0].Email || list.Items[0].Phone != page.Items[0].Phone {
		t.Fatal("directory mask or page bound")
	}
	p.rows = nil
	empty, err := s.Accounts().ManagedUsers(p, "app", "absent@example.test", "", 1)
	if err != nil || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatal("absent lookup must return an empty list")
	}
}
