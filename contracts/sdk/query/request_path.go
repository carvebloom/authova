package query

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

func reference(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for _, ch := range s {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

func requestPath(q Request) (string, error) {
	path := ""
	list := false
	switch q.Operation {
	case "context":
		path = q.Operation
	case "configuration", "users", "agents", "installations", "grants", "audit":
		path = q.Operation
		list = true
	case "user", "agent", "installation", "grant":
		if !reference(q.ID) {
			return "", validationError("a valid object id is required")
		}
		plural := map[string]string{"user": "users", "agent": "agents", "installation": "installations", "grant": "grants"}
		path = plural[q.Operation] + "/" + q.ID
	case "sessions":
		if !reference(q.UserID) {
			return "", validationError("a valid user_id is required")
		}
		path = "users/" + q.UserID + "/sessions"
		list = true
	default:
		return "", validationError("unknown read-only query operation")
	}
	if q.ID != "" && slices.Contains([]string{"context", "configuration", "users", "agents", "installations", "grants", "audit", "sessions"}, q.Operation) {
		return "", validationError("id is not accepted by this query")
	}
	values := url.Values{}
	if list {
		if q.Limit == 0 {
			q.Limit = 20
		}
		if q.Limit < 1 || q.Limit > 100 {
			return "", validationError("limit must be between 1 and 100")
		}
		values.Set("limit", fmt.Sprint(q.Limit))
		if q.Cursor != "" {
			if !reference(q.Cursor) {
				return "", validationError("invalid cursor")
			}
			values.Set("cursor", q.Cursor)
		}
	} else if q.Limit != 0 || q.Cursor != "" {
		return "", validationError("pagination is not accepted by this query")
	}
	filters := q.AgentID != "" || q.InstallationID != "" || q.TenantID != "" || q.UserID != "" && q.Operation != "sessions"
	if q.Operation == "installations" && q.InstallationID != "" {
		return "", validationError("use the installation query to read one installation")
	}
	if filters && q.Operation != "installations" && q.Operation != "grants" {
		return "", validationError("filters are not accepted by this query")
	}
	for k, v := range map[string]string{"agent_id": q.AgentID, "installation_id": q.InstallationID, "tenant_id": q.TenantID, "user_id": q.UserID} {
		if v == "" || k == "user_id" && q.Operation == "sessions" {
			continue
		}
		if len(v) > 128 || strings.ContainsAny(v, "\r\n\x00") {
			return "", validationError("invalid query filter")
		}
		values.Set(k, v)
	}
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	return path, nil
}
