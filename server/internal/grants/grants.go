// Package grants is the connector-agnostic permission layer: connector accounts hold
// credentials in the control plane, grants say which principal may use which resource with
// which actions, and the CredentialBroker mints short-lived material for a specific use
// (e.g. a git credential for one repo on one machine). Every decision is audited.
package grants

import (
	"context"
	"errors"
	"time"
)

// ConnectorID names a connector (github, lark, ...). New connectors register a Connector.
type ConnectorID string

const (
	ConnectorGitHub ConnectorID = "github"
	ConnectorLark   ConnectorID = "lark"
)

// Action is a permission verb.
type Action string

const (
	ActionRead  Action = "read"
	ActionWrite Action = "write"
	ActionAdmin Action = "admin"
)

// PrincipalRef identifies who is asking.
type PrincipalRef struct {
	Type string `json:"type"` // workspace|user|project|machine|thread|api_key
	ID   string `json:"id"`
}

// Request asks for a credential.
type Request struct {
	WorkspaceID string
	Connector   ConnectorID
	Resource    string // e.g. "repo:owner/name"
	Action      Action
	Principals  []PrincipalRef // most specific first: thread, machine, project, user, workspace
	Purpose     string         // "git-credential", "gh-api", ...
}

// Credential is short-lived material handed to a machine for one use.
type Credential struct {
	Username  string     `json:"username,omitempty"`
	Secret    string     `json:"-"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	AccountID string     `json:"accountId"`
	// Source is what minted it when it differs from the account (e.g. "github_app:<id>").
	Source string `json:"source,omitempty"`
}

// Account is a connected connector account.
type Account struct {
	ID           string      `json:"id"`
	WorkspaceID  string      `json:"workspaceId"`
	Connector    ConnectorID `json:"connector"`
	AccountLabel string      `json:"accountLabel"`
	Source       string      `json:"source"`
	Status       string      `json:"status"`
	Scopes       []string    `json:"scopes"`
	// Metadata is connector-private (e.g. the gh host and node a login was found on).
	Metadata      map[string]any `json:"-"`
	LastCheckedAt *time.Time     `json:"lastCheckedAt,omitempty"`
	CreatedAt     time.Time      `json:"createdAt"`
}

// Connector adapts one external system to the broker.
type Connector interface {
	ID() ConnectorID
	// Discover finds accounts available without user input (e.g. host `gh auth status`).
	Discover(ctx context.Context, workspaceID string) ([]Account, error)
	// Mint returns credential material for resource/action using the account.
	Mint(ctx context.Context, acct Account, resource string, action Action) (Credential, error)
	// ParseResource normalises a resource from a request (e.g. git host+path → repo:owner/name).
	ParseResource(raw string) (string, error)
}

var (
	ErrDenied           = errors.New("permission denied")
	ErrNoAccount        = errors.New("no connected account")
	ErrUnknownConnector = errors.New("unknown connector")
)

// Broker decides and mints. Implemented in W5 (internal/grants/broker.go).
type Broker interface {
	Credential(ctx context.Context, req Request) (Credential, error)
	Check(ctx context.Context, req Request) error
	RegisterConnector(c Connector)
	// Identity names the GitHub account commits on a machine are attributed to (W14).
	Identity(ctx context.Context, req IdentityRequest) (GitIdentity, error)
}

// NoopBroker denies everything.
type NoopBroker struct{}

func (NoopBroker) Credential(context.Context, Request) (Credential, error) {
	return Credential{}, ErrDenied
}
func (NoopBroker) Check(context.Context, Request) error { return ErrDenied }
func (NoopBroker) RegisterConnector(Connector)          {}
