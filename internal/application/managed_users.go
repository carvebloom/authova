package application

import (
	"errors"
	"strings"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/secure"
)

// ParseIdentifier preserves an explicit kind. In automatic mode an address
// with a leading plus in its local part is still an email address.
func ParseIdentifier(kind, input string) (string, string, error) {
	if kind == "" {
		kind = "email"
		if strings.HasPrefix(strings.TrimSpace(input), "+") && !strings.Contains(input, "@") {
			kind = "phone"
		}
	}
	value, err := secure.Normalize(kind, input)
	return kind, value, err
}

func MaskUser(u *domain.User) {
	if u.Email != "" {
		u.Email = secure.Mask(u.Email)
	}
	if u.Phone != "" {
		u.Phone = secure.Mask(u.Phone)
	}
}

type managedUsersReader interface {
	FindUser(kind, digest string) (domain.User, error)
	Users(after string, limit int) ([]domain.User, error)
}

type managedUserReader interface {
	User(id string, lock bool) (domain.User, error)
	AdminRole(string) (string, error)
}

// ManagedUsers keeps the legacy ID cursor and masked contact contract.
// The operational directory has a separate chronological cursor.
func (s AccountsService) ManagedUsers(t managedUsersReader, app, query, after string, limit int) (domain.Page[domain.User], error) {
	var empty domain.Page[domain.User]
	if query != "" {
		kind, value, err := ParseIdentifier("", query)
		if err != nil {
			return empty, domain.ErrInvalid
		}
		user, err := t.FindUser(kind, s.deps.Digest(app, "identifier:"+kind, value))
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Page[domain.User]{Items: []domain.User{}}, nil
		}
		if err != nil {
			return empty, err
		}
		MaskUser(&user)
		return domain.Page[domain.User]{Items: []domain.User{user}}, nil
	}
	items, err := t.Users(after, limit+1)
	if err != nil {
		return empty, err
	}
	for i := range items {
		MaskUser(&items[i])
	}
	return domain.PageFromRows(items, limit, func(u domain.User) string { return u.ID }), nil
}

func ManagedUser(tx managedUserReader, id string) (domain.User, error) {
	user, err := tx.User(id, false)
	if err != nil {
		return domain.User{}, err
	}
	MaskUser(&user)
	role, err := tx.AdminRole(user.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.User{}, err
	}
	user.AdminRole = ""
	if err == nil {
		user.AdminRole = role
	}
	return user, nil
}
