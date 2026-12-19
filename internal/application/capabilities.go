package application

import (
	"github.com/carvebloom/authova/internal/domain"
	"github.com/carvebloom/authova/internal/ports"
)

// Use-case capabilities are views of the caller's existing App transaction.
// They never open another connection or change lock ownership.
type ownerGuard interface {
	Organization() (domain.Organization, error)
	OrganizationMember(string) (domain.OrganizationMember, error)
	OrganizationOwnerCount() (int, error)
}

type userChange interface {
	lockedUserChange
	LockOwners() error
}

// Commands executed under the owner lock must not acquire it a second time.
type lockedUserChange interface {
	ownerGuard
	AdminRole(string) (string, error)
	Audit(domain.Audit) error
	CountOwners() (int, error)
	PutUser(domain.User) error
	RevokeSessions(string) error
	User(string, bool) (domain.User, error)
}

type submissionTx interface {
	userChange
	ruleReader
	jobWriter
}

type decisionTx interface {
	userChange
	managerReader
	jobWriter
	Work(id string, lock bool) (ports.Work, error)
	ActiveReports(now int64) (int, error)
}

type ruleChangeTx interface {
	ruleReader
	LockOwners() error
	AdminRole(string) (string, error)
	Audit(domain.Audit) error
	SaveRule(ports.Rule) error
}

type agentContextReader interface {
	AgentByClient(string) (domain.Agent, error)
	AgentInstallation(string, bool) (domain.AgentInstallation, error)
	SharedAgent(string) (domain.Agent, error)
	SharedAgentInstallation(string) (domain.AgentInstallation, error)
}

type agentConsentTx interface {
	agentContextReader
	Audit(domain.Audit) error
	PutAgentGrant(domain.AgentGrant) error
}

type agentIssuanceTx interface {
	agentContextReader
	SharedAgentGrant(string) (domain.AgentGrant, error)
}

type installationTx interface {
	AgentInstallation(string, bool) (domain.AgentInstallation, error)
	Audit(domain.Audit) error
	PutAgentInstallation(domain.AgentInstallation) error
	SharedAgent(string) (domain.Agent, error)
}

type agentRenewTx interface {
	installationTx
	AgentGrant(string, bool) (domain.AgentGrant, error)
	PutAgentGrant(domain.AgentGrant) error
}

type grantRevokeTx interface {
	AgentGrant(string, bool) (domain.AgentGrant, error)
	Audit(domain.Audit) error
	PutAgentGrant(domain.AgentGrant) error
	SharedAgent(string) (domain.Agent, error)
	SharedAgentInstallation(string) (domain.AgentInstallation, error)
}

type agentUpdateTx interface {
	Agent(string, bool) (domain.Agent, error)
	Audit(domain.Audit) error
	PutAgent(domain.Agent) error
}

type agentRecoveryTx interface {
	agentUpdateTx
	LockClient(string) (domain.Client, error)
	PutClient(domain.Client) error
}

type policyReader interface {
	App() (domain.App, error)
	Client(string) (domain.Client, error)
}

type challengeReader interface {
	policyReader
	Flow(string, bool) (domain.Flow, error)
}

type sessionReader interface {
	SessionByHandle(string) (domain.Session, error)
	User(string, bool) (domain.User, error)
}

type recoveryReader interface {
	Idempotency(string, string) ([]byte, error)
}

type loginReader interface {
	AdminRole(string) (string, error)
	Client(string) (domain.Client, error)
	HasActiveConnection([]string) (bool, error)
	ExternalBindings(string) ([]domain.ExternalBinding, error)
	FindUser(string, string) (domain.User, error)
	Passkeys(string) ([]domain.Passkey, error)
}

type operatorReader interface {
	ActiveToken(string) (domain.Token, error)
	AdminRole(string) (string, error)
	Client(string) (domain.Client, error)
	Keys() ([]domain.SigningKey, error)
	LockOwners() error
	Session(string, bool) (domain.Session, error)
	User(string, bool) (domain.User, error)
}

type adminChangeTx interface {
	LockOwners() error
	AdminRole(string) (string, error)
	Audit(domain.Audit) error
	CountOwners() (int, error)
	SetAdminRole(string, string) error
	User(string, bool) (domain.User, error)
}

type userReader interface {
	User(string, bool) (domain.User, error)
}

type notificationWriter interface {
	Enqueue(domain.Message) error
}

type recoveryCodeTx interface {
	Audit(domain.Audit) error
	PutUser(domain.User) error
	User(string, bool) (domain.User, error)
}

type orgProofReader interface {
	AgentByClient(string) (domain.Agent, error)
	App() (domain.App, error)
	Client(string) (domain.Client, error)
	Organization() (domain.Organization, error)
	OrganizationAdmission(string, string) (domain.OrganizationClientAdmission, error)
	OrganizationMember(string) (domain.OrganizationMember, error)
	User(string, bool) (domain.User, error)
}

type teamSessionReader interface {
	credentialReader
	orgProofReader
	AdminRole(string) (string, error)
}

type organizationChangeTx interface {
	Audit(domain.Audit) error
	OrganizationOwnerCount() (int, error)
	UpdateOrganization(domain.Organization) error
}

type membershipTx interface {
	Audit(domain.Audit) error
	OrganizationMember(string) (domain.OrganizationMember, error)
	OrganizationOwnerCount() (int, error)
	PutOrganizationMember(domain.OrganizationMember, int64) error
	User(string, bool) (domain.User, error)
}

type admissionTx interface {
	Audit(domain.Audit) error
	Client(string) (domain.Client, error)
	OrganizationAdmission(string, string) (domain.OrganizationClientAdmission, error)
	OrganizationMember(string) (domain.OrganizationMember, error)
	PutOrganizationAdmission(domain.OrganizationClientAdmission, int64) error
}

type ceremonyWriter interface {
	PutPasskeyCeremony(domain.PasskeyCeremony) error
}

type clientEditor interface {
	Audit(domain.Audit) error
	LockClient(string) (domain.Client, error)
	PutClient(domain.Client) error
	AgentByClient(string) (domain.Agent, error)
}

type signingTx interface {
	App() (domain.App, error)
	Audit(domain.Audit) error
	Keys() ([]domain.SigningKey, error)
	LockOwners() error
	PutKey(domain.SigningKey) error
	UpdateAppConfig(domain.App) error
}

type queryReader interface {
	Agent(string, bool) (domain.Agent, error)
	AgentGrant(string, bool) (domain.AgentGrant, error)
	AgentGrants(domain.AgentFilter) ([]domain.AgentGrant, error)
	AgentInstallation(string, bool) (domain.AgentInstallation, error)
	AgentInstallations(domain.AgentFilter) ([]domain.AgentInstallation, error)
	Agents(string, int) ([]domain.Agent, error)
	App() (domain.App, error)
	Audits(string, int) ([]domain.Audit, error)
	ConnectionPage(string, int) ([]domain.Connection, error)
	Sessions(string, string, int) ([]domain.Session, error)
	User(string, bool) (domain.User, error)
	Users(string, int) ([]domain.User, error)
}
