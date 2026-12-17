package transport

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/carvebloom/authova/internal/application"
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
	"github.com/google/uuid"
)

func (s *Server) sessionSettings(r *http.Request, t ports.AppTx, actor domain.Operator, write bool) (any, error) {
	var change *application.SessionPolicyChange
	if write {
		if r.Method != "POST" || len(r.URL.Query()) != 1 {
			return nil, domain.ErrInvalid
		}
		if !application.CanManageAppSecurity(actor) {
			return nil, domain.ErrForbidden
		}
		change = &application.SessionPolicyChange{}
		if decode(r, change) != nil {
			return nil, domain.ErrInvalid
		}
	}
	return s.Service.Sessions().Settings(t, actor, change)
}

func pagePosition(cursor string) (int64, string, error) {
	var before int64
	var id string
	var err error
	if cursor != "" {
		stamp, key, ok := strings.Cut(cursor, ".")
		before, err = strconv.ParseInt(stamp, 10, 64)
		if !ok || err != nil || before < 0 || len(key) != 36 || uuid.Validate(key) != nil {
			return 0, "", domain.ErrInvalid
		}
		id = key
	}
	return before, id, nil
}
