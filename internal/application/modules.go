package application

import (
	"context"
	"time"

	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Modules are lightweight views of dependencies wired at the composition root.
// Construct them after applying options. They never keep a transaction open.
type appStore interface {
	App(context.Context, domain.Scope, bool, func(ports.AppTx) error) error
}
type tenantStore interface {
	appStore
	Platform(context.Context, bool, func(ports.PlatformTx) error) error
}
type clock interface{ Now() time.Time }
type proofTools interface {
	clock
	Digest(string, string, string) string
}
type loginTools interface {
	proofTools
	LiveFlow(domain.Flow) error
}
type passwordTools interface {
	proofTools
	CheckPassword(context.Context, string, string) error
}
type authenticationTools interface {
	OrganizationLogin(teamSessionReader, domain.Scope, domain.Flow, string) (OrganizationLogin, error)
	loginTools
	passwordTools
	HashPassword(context.Context, string) (string, error)
}

type AuthenticationService struct {
	agents                AgentsService
	deps                  authenticationTools
	store                 appStore
	sessions              SessionsService
	challengeLimiter      ports.RateLimiter
	observeChallengeLimit func(string)
}

func (s *Service) Authentication() AuthenticationService {
	return AuthenticationService{agents: s.Agents(), deps: s, store: s.Store, sessions: s.Sessions(), challengeLimiter: s.ChallengeLimiter, observeChallengeLimit: s.ObserveChallengeLimit}
}

type SessionsService struct {
	deps   loginTools
	store  appStore
	agents AgentsService
}

func (s *Service) Sessions() SessionsService {
	return SessionsService{deps: s, store: s.Store, agents: s.Agents()}
}

type AccountsService struct {
	deps  passwordTools
	store tenantStore
}

func (s *Service) Accounts() AccountsService { return AccountsService{deps: s, store: s.Store} }

type ReportingService struct {
	deps          clock
	store         tenantStore
	accounts      AccountsService
	observeReport func(time.Duration, error)
}

func (s *Service) Reporting() ReportingService {
	return ReportingService{deps: s, store: s.Store, accounts: s.Accounts(), observeReport: s.ObserveReport}
}

type organizationTools interface {
	clock
	Operator(context.Context, string, bool) (domain.Operator, error)
	ManagementClient(domain.App) domain.Client
	NewSigningKey(string) (domain.SigningKey, error)
}
type OrganizationsService struct {
	deps    organizationTools
	store   tenantStore
	vault   interface{ Digest(string, string) string }
	baseURL string
}

func (s *Service) Organizations() OrganizationsService {
	return OrganizationsService{deps: s, store: s.Store, vault: s.Vault, baseURL: s.BaseURL}
}

type agentTools interface {
	proofTools
	AppManage(context.Context, string, domain.Scope, bool, bool, func(ports.AppTx, domain.Operator) error) error
}
type AgentsService struct {
	deps     agentTools
	insecure bool
}

func (s *Service) Agents() AgentsService { return AgentsService{deps: s, insecure: s.Insecure} }
