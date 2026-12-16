package domain

// SessionPolicy applies at issuance, per user within an App. An unset policy
// preserves the historical unlimited count and 30-day lifetime.
type SessionPolicy struct {
	Limit    int    `json:"limit"`
	Overflow string `json:"overflow"`
	Hours    int    `json:"hours"`
}

func (p SessionPolicy) Valid() bool {
	return p.Limit >= 0 && p.Limit <= 50 && p.Hours >= 1 && p.Hours <= 720 && (p.Overflow == "reject" || p.Overflow == "oldest" && p.Limit > 0)
}
func (a App) EffectiveSessions() SessionPolicy {
	if a.SessionPolicy == (SessionPolicy{}) {
		return SessionPolicy{Hours: 720, Overflow: "reject"}
	}
	return a.SessionPolicy
}
