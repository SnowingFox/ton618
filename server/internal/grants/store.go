package grants

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// Account statuses (connector_accounts.status).
const (
	AccountConnected      = "connected"
	AccountNeedsReconnect = "needs_reconnect"
	AccountDisabled       = "disabled"
)

var (
	ErrInvalidGrant  = errors.New("invalid grant")
	ErrGrantNotFound = errors.New("grant not found")
)

// ConnectorInfo describes a connector and its accounts (JSON: @ton618/core/protocol
// ConnectorInfo).
type ConnectorInfo struct {
	ID           ConnectorID `json:"id"`
	Name         string      `json:"name"`
	ResourceHint string      `json:"resourceHint"`
	Accounts     []Account   `json:"accounts"`
}

// Describer is implemented by connectors that name themselves for the UI.
type Describer interface {
	Name() string
	ResourceHint() string
}

// ImplicitGranter is implemented by connectors that allow the whole workspace something while
// no explicit grants exist (GitHub: read+write on every repo its accounts reach).
type ImplicitGranter interface {
	ImplicitGrant() *ImplicitGrant
}

// knownConnectors are listed even before a Connector registers or any account exists.
var knownConnectors = []ConnectorInfo{
	{ID: ConnectorGitHub, Name: "GitHub", ResourceHint: "repo:owner/name"},
	{ID: ConnectorLark, Name: "Lark", ResourceHint: "chat:<id> or doc:<token>"},
}

// CreateGrantInput is the body of POST /api/grants (JSON: CreateGrantInput).
type CreateGrantInput struct {
	Connector     ConnectorID `json:"connector"`
	AccountID     string      `json:"accountId,omitempty"`
	PrincipalType string      `json:"principalType"`
	PrincipalID   string      `json:"principalId,omitempty"`
	Resource      string      `json:"resource,omitempty"`
	Actions       []Action    `json:"actions"`
	ExpiresInDays int         `json:"expiresInDays,omitempty"`
}

// Store holds the connector registry, connector accounts, grants and stored secrets, and
// decides requests. The CredentialBroker mints on top of it.
type Store struct {
	db   *db.DB
	box  *SecretBox
	sink telemetry.Sink
	now  func() time.Time
	// known are the knownConnectors that this server offers.
	known []ConnectorInfo

	mu         sync.RWMutex
	connectors map[ConnectorID]Connector
	order      []ConnectorID
}

// StoreOptions configures a Store. Everything is optional.
type StoreOptions struct {
	// Without are connectors that this server doesn't offer.
	Without []ConnectorID
	// Secrets seals stored connector secrets; without it SetAccountSecret/AccountSecret fail.
	Secrets   *SecretBox
	Telemetry telemetry.Sink
	Now       func() time.Time
}

// NewStore builds a Store over the main database.
func NewStore(store *db.DB, opts StoreOptions) *Store {
	s := &Store{db: store, box: opts.Secrets, sink: opts.Telemetry, now: opts.Now, connectors: map[ConnectorID]Connector{}}
	s.known = slices.DeleteFunc(slices.Clone(knownConnectors), func(k ConnectorInfo) bool { return slices.Contains(opts.Without, k.ID) })
	if s.sink == nil {
		s.sink = telemetry.NoopSink{}
	}
	if s.now == nil {
		s.now = time.Now
	}
	return s
}

// RegisterConnector adds or replaces a connector.
func (s *Store) RegisterConnector(c Connector) {
	if c == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.connectors[c.ID()]; !ok {
		s.order = append(s.order, c.ID())
	}
	s.connectors[c.ID()] = c
}

// Connector returns a registered connector.
func (s *Store) Connector(id ConnectorID) (Connector, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.connectors[id]
	return c, ok
}

// KnownConnector reports whether id is registered or one of the built-in known connectors.
func (s *Store) KnownConnector(id ConnectorID) bool {
	if _, ok := s.Connector(id); ok {
		return true
	}
	for _, k := range s.known {
		if k.ID == id {
			return true
		}
	}
	return false
}

// Connectors lists known and registered connectors (stable order: built-ins, then others in
// registration order) with the workspace's accounts.
func (s *Store) Connectors(ctx context.Context, workspaceID string) ([]ConnectorInfo, error) {
	rows, err := s.db.ListConnectorAccounts(ctx, workspaceID, "")
	if err != nil {
		return nil, err
	}
	byConnector := map[ConnectorID][]Account{}
	for _, r := range rows {
		byConnector[ConnectorID(r.Connector)] = append(byConnector[ConnectorID(r.Connector)], accountFromRow(r))
	}

	s.mu.RLock()
	infos := make([]ConnectorInfo, 0, len(s.known)+len(s.order))
	seen := map[ConnectorID]bool{}
	add := func(info ConnectorInfo) {
		if c, ok := s.connectors[info.ID]; ok {
			if d, ok := c.(Describer); ok {
				info.Name, info.ResourceHint = d.Name(), d.ResourceHint()
			}
		}
		info.Accounts = byConnector[info.ID]
		if info.Accounts == nil {
			info.Accounts = []Account{}
		}
		seen[info.ID] = true
		infos = append(infos, info)
	}
	for _, k := range s.known {
		add(k)
	}
	for _, id := range s.order {
		if !seen[id] {
			add(ConnectorInfo{ID: id, Name: string(id)})
		}
	}
	s.mu.RUnlock()
	return infos, nil
}

func accountFromRow(r db.ConnectorAccountRow) Account {
	scopes := r.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return Account{
		ID:            r.ID,
		WorkspaceID:   r.WorkspaceID,
		Connector:     ConnectorID(r.Connector),
		AccountLabel:  r.AccountLabel,
		Source:        r.Source,
		Status:        r.Status,
		Scopes:        scopes,
		Metadata:      r.Metadata,
		LastCheckedAt: r.LastCheckedAt,
		CreatedAt:     r.CreatedAt,
	}
}

// Accounts lists the workspace's accounts of a connector ("" = all).
func (s *Store) Accounts(ctx context.Context, workspaceID string, connector ConnectorID) ([]Account, error) {
	rows, err := s.db.ListConnectorAccounts(ctx, workspaceID, string(connector))
	if err != nil {
		return nil, err
	}
	out := make([]Account, 0, len(rows))
	for _, r := range rows {
		out = append(out, accountFromRow(r))
	}
	return out, nil
}

// UpsertAccount stores an account found by a connector (keyed by workspace, connector, label).
func (s *Store) UpsertAccount(ctx context.Context, a Account) (Account, error) {
	if a.WorkspaceID == "" || a.Connector == "" || strings.TrimSpace(a.AccountLabel) == "" {
		return Account{}, errors.New("account needs a workspace, connector and label")
	}
	row, err := s.db.UpsertConnectorAccount(ctx, db.ConnectorAccountRow{
		ID:            a.ID,
		WorkspaceID:   a.WorkspaceID,
		Connector:     string(a.Connector),
		AccountLabel:  strings.TrimSpace(a.AccountLabel),
		Source:        a.Source,
		Status:        a.Status,
		Scopes:        a.Scopes,
		Metadata:      a.Metadata,
		LastCheckedAt: a.LastCheckedAt,
	})
	if err != nil {
		return Account{}, err
	}
	return accountFromRow(row), nil
}

// Discover asks the connector for the accounts it can find without user input, stores them,
// and marks previously found accounts of the same source that are gone as needs_reconnect.
// It returns the connector's accounts after the update.
func (s *Store) Discover(ctx context.Context, workspaceID string, id ConnectorID) ([]Account, error) {
	c, ok := s.Connector(id)
	if !ok {
		if s.KnownConnector(id) {
			return nil, fmt.Errorf("%w: %s has no account discovery yet", ErrUnknownConnector, id)
		}
		return nil, fmt.Errorf("%w: %s", ErrUnknownConnector, id)
	}
	found, err := c.Discover(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	keepBySource := map[string][]string{}
	for _, a := range found {
		a.WorkspaceID, a.Connector = workspaceID, id
		saved, err := s.UpsertAccount(ctx, a)
		if err != nil {
			return nil, err
		}
		keepBySource[saved.Source] = append(keepBySource[saved.Source], saved.ID)
	}
	if src, ok := c.(interface{ DiscoverySource() string }); ok {
		if _, seen := keepBySource[src.DiscoverySource()]; !seen {
			keepBySource[src.DiscoverySource()] = nil
		}
	}
	for source, keep := range keepBySource {
		if err := s.db.MarkConnectorAccountsMissing(ctx, workspaceID, string(id), source, keep, AccountNeedsReconnect); err != nil {
			return nil, err
		}
	}
	return s.Accounts(ctx, workspaceID, id)
}

// SetAccountSecret seals and stores a secret for an account (connectors that hold tokens).
func (s *Store) SetAccountSecret(ctx context.Context, workspaceID, accountID string, secret []byte) error {
	if s.box == nil {
		return errors.New("no secret key configured")
	}
	sealed, err := s.box.Seal(secret, []byte(workspaceID+"/"+accountID))
	if err != nil {
		return err
	}
	return s.db.SetConnectorAccountSecret(ctx, workspaceID, accountID, sealed)
}

// AccountSecret opens an account's stored secret.
func (s *Store) AccountSecret(ctx context.Context, workspaceID, accountID string) ([]byte, error) {
	if s.box == nil {
		return nil, errors.New("no secret key configured")
	}
	sealed, err := s.db.GetConnectorAccountSecret(ctx, workspaceID, accountID)
	if err != nil {
		return nil, err
	}
	return s.box.Open(sealed, []byte(workspaceID+"/"+accountID))
}

// --- grants ---

func grantFromRow(r db.PermissionGrantRow) Grant {
	actions := make([]Action, 0, len(r.Actions))
	for _, a := range r.Actions {
		actions = append(actions, Action(a))
	}
	return Grant{
		ID: r.ID, WorkspaceID: r.WorkspaceID, Connector: ConnectorID(r.Connector), AccountID: r.AccountID,
		PrincipalType: r.PrincipalType, PrincipalID: r.PrincipalID, Resource: r.Resource, Actions: actions,
		ExpiresAt: r.ExpiresAt, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt,
	}
}

// Grants lists the workspace's grants, optionally for one connector.
func (s *Store) Grants(ctx context.Context, workspaceID string, connector ConnectorID) ([]Grant, error) {
	rows, err := s.db.ListPermissionGrants(ctx, workspaceID, string(connector))
	if err != nil {
		return nil, err
	}
	out := make([]Grant, 0, len(rows))
	for _, r := range rows {
		out = append(out, grantFromRow(r))
	}
	return out, nil
}

// PatternNormalizer is implemented by connectors whose grant patterns need the same
// normalization as resources (GitHub: `acme/*` and `https://github.com/acme/*` → `repo:acme/*`).
type PatternNormalizer interface {
	NormalizePattern(raw string) (string, error)
}

// NormalizeResource normalizes a grant pattern or request resource for a connector: `*` stays;
// patterns go through the connector's NormalizePattern (as written when it has none); anything
// else through its ParseResource.
func (s *Store) NormalizeResource(id ConnectorID, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "*" {
		return "*", nil
	}
	c, ok := s.Connector(id)
	if strings.Contains(raw, "*") {
		if pn, isPN := c.(PatternNormalizer); ok && isPN {
			return pn.NormalizePattern(raw)
		}
		return raw, nil
	}
	if ok {
		return c.ParseResource(raw)
	}
	return raw, nil
}

// CreateGrant validates and stores a grant. actor is recorded as created_by and audited.
func (s *Store) CreateGrant(ctx context.Context, workspaceID string, in CreateGrantInput, actorKind, actorID string) (Grant, error) {
	in.Connector = ConnectorID(strings.TrimSpace(string(in.Connector)))
	if !s.KnownConnector(in.Connector) {
		return Grant{}, fmt.Errorf("%w: unknown connector %q", ErrInvalidGrant, in.Connector)
	}
	in.PrincipalType = strings.TrimSpace(in.PrincipalType)
	if !ValidPrincipalType(in.PrincipalType) {
		return Grant{}, fmt.Errorf("%w: principalType must be one of workspace, user, project, machine, thread, api_key", ErrInvalidGrant)
	}
	in.PrincipalID = strings.TrimSpace(in.PrincipalID)
	if in.PrincipalID == "" {
		in.PrincipalID = "*"
	}
	if in.PrincipalType == PrincipalWorkspace && in.PrincipalID != "*" && in.PrincipalID != workspaceID {
		return Grant{}, fmt.Errorf("%w: a workspace grant must name this workspace", ErrInvalidGrant)
	}
	if len(in.Actions) == 0 {
		return Grant{}, fmt.Errorf("%w: actions must list read, write or admin", ErrInvalidGrant)
	}
	seen := map[Action]bool{}
	actions := make([]string, 0, len(in.Actions))
	for _, a := range in.Actions {
		if !ValidAction(a) {
			return Grant{}, fmt.Errorf("%w: unknown action %q", ErrInvalidGrant, a)
		}
		if !seen[a] {
			seen[a] = true
			actions = append(actions, string(a))
		}
	}
	resource, err := s.NormalizeResource(in.Connector, in.Resource)
	if err != nil {
		return Grant{}, fmt.Errorf("%w: %v", ErrInvalidGrant, err)
	}
	if in.ExpiresInDays < 0 || in.ExpiresInDays > 3650 {
		return Grant{}, fmt.Errorf("%w: expiresInDays must be between 0 and 3650", ErrInvalidGrant)
	}
	in.AccountID = strings.TrimSpace(in.AccountID)
	if in.AccountID != "" {
		acct, err := s.db.GetConnectorAccount(ctx, workspaceID, in.AccountID)
		if errors.Is(err, db.ErrNotFound) || (err == nil && ConnectorID(acct.Connector) != in.Connector) {
			return Grant{}, fmt.Errorf("%w: account %q is not a %s account of this workspace", ErrInvalidGrant, in.AccountID, in.Connector)
		}
		if err != nil {
			return Grant{}, err
		}
	}
	var expires *time.Time
	if in.ExpiresInDays > 0 {
		t := s.now().UTC().AddDate(0, 0, in.ExpiresInDays)
		expires = &t
	}
	row, err := s.db.CreatePermissionGrant(ctx, db.PermissionGrantRow{
		ID: uuid.NewString(), WorkspaceID: workspaceID, Connector: string(in.Connector), AccountID: in.AccountID,
		PrincipalType: in.PrincipalType, PrincipalID: in.PrincipalID, Resource: resource, Actions: actions,
		ExpiresAt: expires, CreatedBy: actorID,
	})
	if err != nil {
		return Grant{}, err
	}
	g := grantFromRow(row)
	s.sink.Audit(telemetry.AuditEntry{
		Time: s.now().UTC(), WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "grant.create", Resource: string(g.Connector) + ":" + g.Resource, Outcome: "allowed",
		Detail: map[string]any{"grantId": g.ID, "principalType": g.PrincipalType, "principalId": g.PrincipalID, "actions": actions},
	})
	return g, nil
}

// DeleteGrant removes a grant.
func (s *Store) DeleteGrant(ctx context.Context, workspaceID, id, actorKind, actorID string) error {
	row, err := s.db.DeletePermissionGrant(ctx, workspaceID, id)
	if errors.Is(err, db.ErrNotFound) {
		return ErrGrantNotFound
	}
	if err != nil {
		return err
	}
	s.sink.Audit(telemetry.AuditEntry{
		Time: s.now().UTC(), WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "grant.delete", Resource: row.Connector + ":" + row.Resource, Outcome: "allowed",
		Detail: map[string]any{"grantId": row.ID, "principalType": row.PrincipalType, "principalId": row.PrincipalID},
	})
	return nil
}

// --- decisions ---

// ExpandPrincipals completes a request's principals from the database: a thread adds its
// machine (when it runs on one), project and creating user; a machine adds its project and
// owner; the workspace is always last. A thread that runs on a different machine than the
// requesting machine is dropped, so a machine can't borrow another machine's thread grants.
func (s *Store) ExpandPrincipals(ctx context.Context, workspaceID string, refs []PrincipalRef) ([]PrincipalRef, error) {
	refs = SortPrincipals(refs)
	var machineID string
	for _, r := range refs {
		if r.Type == PrincipalMachine {
			machineID = r.ID
		}
	}
	out := make([]PrincipalRef, 0, len(refs)+4)
	for _, r := range refs {
		switch r.Type {
		case PrincipalThread:
			projectID, userID, threadMachine, err := s.db.ThreadPrincipalContext(ctx, workspaceID, r.ID)
			if errors.Is(err, db.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if machineID != "" && threadMachine != machineID {
				continue
			}
			out = append(out, r)
			if threadMachine != "" {
				out = append(out, PrincipalRef{Type: PrincipalMachine, ID: threadMachine})
			}
			if projectID != "" {
				out = append(out, PrincipalRef{Type: PrincipalProject, ID: projectID})
			}
			if userID != "" {
				out = append(out, PrincipalRef{Type: PrincipalUser, ID: userID})
			}
		case PrincipalMachine:
			out = append(out, r)
			projectID, ownerID, err := s.db.MachinePrincipalContext(ctx, workspaceID, r.ID)
			if err != nil && !errors.Is(err, db.ErrNotFound) {
				return nil, err
			}
			if projectID != "" {
				out = append(out, PrincipalRef{Type: PrincipalProject, ID: projectID})
			}
			if ownerID != "" {
				out = append(out, PrincipalRef{Type: PrincipalUser, ID: ownerID})
			}
		case PrincipalWorkspace:
			// Added once at the end, as this workspace.
		default:
			out = append(out, r)
		}
	}
	out = append(out, PrincipalRef{Type: PrincipalWorkspace, ID: workspaceID})
	return SortPrincipals(out), nil
}

// Decide evaluates a request: normalizes the resource, expands principals, applies the
// grants (or the connector's implicit default), and picks the account to use. An allowed
// decision with no usable account comes back denied with ErrNoAccount.
func (s *Store) Decide(ctx context.Context, req Request) (Decision, Request, *Account, error) {
	if strings.TrimSpace(req.WorkspaceID) == "" {
		return Decision{Reason: "the request names no workspace"}, req, nil, ErrDenied
	}
	if !s.KnownConnector(req.Connector) {
		return Decision{Reason: fmt.Sprintf("unknown connector %q", req.Connector)}, req, nil, ErrUnknownConnector
	}
	resource, err := s.NormalizeResource(req.Connector, req.Resource)
	if err != nil {
		return Decision{Reason: err.Error()}, req, nil, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	if strings.Contains(resource, "*") {
		return Decision{Reason: "a request must name one resource, not a pattern"}, req, nil, ErrDenied
	}
	req.Resource = resource
	principals, err := s.ExpandPrincipals(ctx, req.WorkspaceID, req.Principals)
	if err != nil {
		return Decision{}, req, nil, err
	}
	req.Principals = principals

	grants, err := s.Grants(ctx, req.WorkspaceID, req.Connector)
	if err != nil {
		return Decision{}, req, nil, err
	}
	var implicit *ImplicitGrant
	if c, ok := s.Connector(req.Connector); ok {
		if ig, ok := c.(ImplicitGranter); ok {
			implicit = ig.ImplicitGrant()
		}
	}
	d := Evaluate(req, grants, implicit, s.now())
	if !d.Allowed {
		return d, req, nil, ErrDenied
	}
	d.AccountBound = d.AccountID != ""
	acct, err := s.pickAccount(ctx, req, d.AccountID)
	if err != nil {
		d.Allowed = false
		d.Reason = err.Error()
		return d, req, nil, err
	}
	d.AccountID = acct.ID
	return d, req, &acct, nil
}

// pickAccount returns the account to use: the grant's account when it names one, else the
// connected account whose label owns the resource (repo:<owner>/…), else the oldest one.
func (s *Store) pickAccount(ctx context.Context, req Request, accountID string) (Account, error) {
	accts, err := s.Accounts(ctx, req.WorkspaceID, req.Connector)
	if err != nil {
		return Account{}, err
	}
	connected := make([]Account, 0, len(accts))
	for _, a := range accts {
		if a.Status == AccountConnected {
			connected = append(connected, a)
		}
	}
	if accountID != "" {
		for _, a := range connected {
			if a.ID == accountID {
				return a, nil
			}
		}
		return Account{}, fmt.Errorf("%w: the granted %s account is not connected", ErrNoAccount, req.Connector)
	}
	if len(connected) == 0 {
		return Account{}, fmt.Errorf("%w: connect a %s account first", ErrNoAccount, req.Connector)
	}
	owner := resourceOwner(req.Resource)
	sort.SliceStable(connected, func(i, j int) bool {
		return strings.EqualFold(connected[i].AccountLabel, owner) && !strings.EqualFold(connected[j].AccountLabel, owner)
	})
	if c, ok := s.Connector(req.Connector); ok {
		if o, ok := c.(AccountOrderer); ok {
			o.OrderAccounts(connected)
		}
	}
	return connected[0], nil
}

// resourceOwner returns "owner" from "kind:owner/name".
func resourceOwner(resource string) string {
	if i := strings.Index(resource, ":"); i >= 0 {
		resource = resource[i+1:]
	}
	if i := strings.Index(resource, "/"); i >= 0 {
		return resource[:i]
	}
	return resource
}
