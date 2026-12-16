package application

import (
	"strconv"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

type directoryReader interface {
	Directory(ports.DirectoryFilter) ([]domain.User, error)
}

// ListAccounts reads one extra row to establish continuation. Always use
// the last visible row as cursor, including when timestamps are tied.
func ListAccounts(t directoryReader, filter ports.DirectoryFilter) (AccountPage, error) {
	limit := filter.Limit
	if limit != 20 && limit != 50 && limit != 100 {
		return AccountPage{}, domain.ErrInvalid
	}
	filter.Limit++
	users, err := t.Directory(filter)
	if err != nil {
		return AccountPage{}, err
	}
	page := AccountPage{Items: make([]AccountRow, 0, min(limit, len(users)))}
	for _, u := range users[:min(limit, len(users))] {
		page.Items = append(page.Items, AccountSummary(u))
	}
	if len(users) > limit {
		last := users[limit-1]
		page.Next = strconv.FormatInt(last.CreatedAt.Unix(), 10) + "." + last.ID
	}
	return page, nil
}
