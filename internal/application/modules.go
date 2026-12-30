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
	platformStore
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
	checkLoginPassword(context.Context, string, string) error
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
	accountPolicy
	deps  passwordTools
	store tenantStore
}

func (s *Service) Accounts() AccountsService {
	return AccountsService{accountPolicy: accountPolicy{s}, deps: s, store: s.Store}
}

type ReportingService struct {
	batchRows     int
	manager       appManager
	deps          clock
	store         tenantStore
	policy        accountPolicy
	observeReport func(time.Duration, error)
}

func (s *Service) Reporting() ReportingService {
	return ReportingService{batchRows: ports.MaxReportRowsPerBatch, manager: s, deps: s, store: s.Store, policy: accountPolicy{s}, observeReport: s.ObserveReport}
}

type organizationTools interface {
	clock
	ManagementClient(domain.App) domain.Client
}
type OrganizationsService struct {
	signing  SigningService
	platform PlatformService
	deps     organizationTools
	store    tenantStore
	vault    interface{ Digest(string, string) string }
	baseURL  string
}

func (s *Service) Organizations() OrganizationsService {
	return OrganizationsService{signing: s.Signing(), platform: s.Platform(), deps: s, store: s.Store, vault: s.Vault, baseURL: s.BaseURL}
}

type managedAppTools interface {
	proofTools
	appManager
}

type appManager interface {
	AppManage(context.Context, string, domain.Scope, ManagementAccess, func(ports.AppTx, domain.Operator) error) error
}
type AgentsService struct {
	deps     managedAppTools
	insecure bool
}

func (s *Service) Agents() AgentsService { return AgentsService{deps: s, insecure: s.Insecure} }

type platformStore interface {
	Platform(context.Context, bool, func(ports.PlatformTx) error) error
}
type platformTools interface {
	clock
	CheckPassword(context.Context, string, string) error
	HashPassword(context.Context, string) (string, error)
	JWTManager(context.Context, string, bool) (domain.Operator, error)
}
type PlatformService struct {
	store platformStore
	deps  platformTools
	vault interface{ Digest(string, string) string }
}

func (s *Service) Platform() PlatformService {
	return PlatformService{store: s.Store, deps: s, vault: s.Vault}
}

type recoveryTools interface {
	proofTools
	HashPassword(context.Context, string) (string, error)
}

// RecoveryService is for offline maintenance only. It has no HTTP entry point.
type RecoveryService struct {
	signing SigningService
	store   tenantStore
	deps    recoveryTools
}

func (s *Service) Recovery() RecoveryService {
	return RecoveryService{signing: s.Signing(), store: s.Store, deps: s}
}

type selfCareTools interface {
	loginTools
	passwordTools
	HashPassword(context.Context, string) (string, error)
}

type SelfCareService struct {
	store    appStore
	deps     selfCareTools
	sessions SessionsService
}

func (s *Service) SelfCare() SelfCareService {
	return SelfCareService{store: s.Store, deps: s, sessions: s.Sessions()}
}

type PasskeysService struct {
	store    appStore
	deps     loginTools
	sessions SessionsService
	baseURL  string
}

func (s *Service) Passkeys() PasskeysService {
	return PasskeysService{store: s.Store, deps: s, sessions: s.Sessions(), baseURL: s.BaseURL}
}

// ConnectionsService manages upstream configuration. Login and identity
// linking belong to AuthenticationService, not the management transaction.
type ConnectionsService struct {
	clock    clock
	insecure bool
}

func (s *Service) Connections() ConnectionsService {
	return ConnectionsService{clock: s, insecure: s.Insecure}
}

type ClientsService struct {
	deps     managedAppTools
	insecure bool
}

func (s *Service) Clients() ClientsService { return ClientsService{deps: s, insecure: s.Insecure} }

type SigningService struct{ clock clock }

func (s *Service) Signing() SigningService { return SigningService{clock: s} }
