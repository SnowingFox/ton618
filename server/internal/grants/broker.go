package grants

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// DefaultMintCacheTTL is how long a minted credential is reused for the same account,
// resource and action.
const DefaultMintCacheTTL = 60 * time.Second

// CredentialBroker implements Broker: it decides a request with the Store, mints material
// through the connector, caches it briefly, and audits every decision (credential.mint,
// allowed or denied) without the secret.
type CredentialBroker struct {
	store *Store
	sink  telemetry.Sink
	now   func() time.Time
	ttl   time.Duration

	mu    sync.Mutex
	cache map[string]cachedCredential
}

type cachedCredential struct {
	cred    Credential
	expires time.Time
}

var _ Broker = (*CredentialBroker)(nil)

// BrokerOptions configures a CredentialBroker. Everything is optional.
type BrokerOptions struct {
	Telemetry telemetry.Sink
	CacheTTL  time.Duration // default 60s; negative disables the cache
	Now       func() time.Time
}

// NewBroker builds a broker over store.
func NewBroker(store *Store, opts BrokerOptions) *CredentialBroker {
	b := &CredentialBroker{store: store, sink: opts.Telemetry, now: opts.Now, ttl: opts.CacheTTL, cache: map[string]cachedCredential{}}
	if b.sink == nil {
		b.sink = store.sink
	}
	if b.now == nil {
		b.now = store.now
	}
	if b.ttl == 0 {
		b.ttl = DefaultMintCacheTTL
	}
	return b
}

// Store returns the broker's grant store.
func (b *CredentialBroker) Store() *Store { return b.store }

// RegisterConnector adds a connector to the underlying store.
func (b *CredentialBroker) RegisterConnector(c Connector) { b.store.RegisterConnector(c) }

// Check decides req without minting. It returns nil when allowed, ErrDenied (or
// ErrNoAccount / ErrUnknownConnector) otherwise.
func (b *CredentialBroker) Check(ctx context.Context, req Request) error {
	_, err := b.Explain(ctx, req)
	return err
}

// Explain decides req and returns the decision with its reason (POST /api/grants/check).
func (b *CredentialBroker) Explain(ctx context.Context, req Request) (Decision, error) {
	d, _, _, err := b.store.Decide(ctx, req)
	return d, err
}

// Credential decides req, mints (or reuses a fresh cached) credential and audits the result.
func (b *CredentialBroker) Credential(ctx context.Context, req Request) (Credential, error) {
	d, norm, acct, err := b.store.Decide(ctx, req)
	if err != nil {
		b.audit(norm, d, "denied", err, nil)
		return Credential{}, err
	}
	conn, ok := b.store.Connector(norm.Connector)
	if !ok {
		err := fmt.Errorf("%w: %s can't mint credentials", ErrUnknownConnector, norm.Connector)
		b.audit(norm, d, "error", err, acct)
		return Credential{}, err
	}

	// The creator is part of the key: an unbound GitHub mint may hand out their own token.
	key := strings.Join([]string{norm.WorkspaceID, string(norm.Connector), acct.ID, norm.Resource, string(norm.Action), creatorUser(norm.Principals)}, "\x00")
	now := b.now()
	if b.ttl > 0 {
		b.mu.Lock()
		c, hit := b.cache[key]
		b.mu.Unlock()
		if hit && now.Before(c.expires) {
			b.audit(norm, d, "allowed", nil, acct, "cached", true)
			return c.cred, nil
		}
	}

	cred, err := conn.Mint(withMintRequest(ctx, norm, d.AccountBound), *acct, norm.Resource, norm.Action)
	if err != nil {
		b.audit(norm, d, "error", err, acct)
		return Credential{}, err
	}
	if cred.AccountID == "" {
		cred.AccountID = acct.ID
	}
	if b.ttl > 0 {
		expires := now.Add(b.ttl)
		if cred.ExpiresAt != nil && cred.ExpiresAt.Before(expires) {
			expires = *cred.ExpiresAt
		}
		b.mu.Lock()
		for k, c := range b.cache {
			if !now.Before(c.expires) {
				delete(b.cache, k)
			}
		}
		b.cache[key] = cachedCredential{cred: cred, expires: expires}
		b.mu.Unlock()
	}
	if cred.Source != "" {
		b.audit(norm, d, "allowed", nil, acct, "source", cred.Source)
	} else {
		b.audit(norm, d, "allowed", nil, acct)
	}
	return cred, nil
}

// Forget drops cached credentials of an account (e.g. after it was disconnected).
func (b *CredentialBroker) Forget(accountID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k := range b.cache {
		if strings.Contains(k, "\x00"+accountID+"\x00") {
			delete(b.cache, k)
		}
	}
}

// audit records a credential.mint decision. extra is key/value pairs for Detail.
func (b *CredentialBroker) audit(req Request, d Decision, outcome string, err error, acct *Account, extra ...any) {
	actorKind, actorID := "", ""
	principals := make([]string, 0, len(req.Principals))
	for _, p := range req.Principals {
		principals = append(principals, p.Type+":"+p.ID)
		if actorKind == "" {
			actorKind, actorID = p.Type, p.ID
		}
	}
	detail := map[string]any{
		"connector":  string(req.Connector),
		"action":     string(req.Action),
		"purpose":    req.Purpose,
		"principals": principals,
		"reason":     d.Reason,
	}
	if d.GrantID != "" {
		detail["grantId"] = d.GrantID
	}
	if d.Implicit {
		detail["implicit"] = true
	}
	if d.Principal != nil {
		detail["decidedBy"] = d.Principal.Type + ":" + d.Principal.ID
	}
	if acct != nil {
		detail["accountId"] = acct.ID
		detail["account"] = acct.AccountLabel
	}
	if err != nil {
		detail["error"] = errorCode(err)
	}
	for i := 0; i+1 < len(extra); i += 2 {
		if k, ok := extra[i].(string); ok {
			detail[k] = extra[i+1]
		}
	}
	b.sink.Audit(telemetry.AuditEntry{
		Time:        b.now().UTC(),
		WorkspaceID: req.WorkspaceID,
		ActorKind:   actorKind,
		ActorID:     actorID,
		Action:      "credential.mint",
		Resource:    string(req.Connector) + ":" + req.Resource,
		Outcome:     outcome,
		Detail:      detail,
	})
}

// errorCode reduces an error to a stable code plus message for the audit log. Connector
// errors come from gh output (stderr first lines), which never contains the token.
func errorCode(err error) string {
	switch {
	case errors.Is(err, ErrNoAccount):
		return "no_account: " + err.Error()
	case errors.Is(err, ErrUnknownConnector):
		return "unknown_connector: " + err.Error()
	case errors.Is(err, ErrDenied):
		return "denied"
	case errors.Is(err, db.ErrNotFound):
		return "not_found"
	}
	return err.Error()
}

// GitCredential answers a machine daemon's git credential-helper request (the node.credential
// frame): the repository comes from host+path, the principals from the authenticated node
// (its machine and workspace) and the thread the daemon names. git doesn't say whether it
// will fetch or push, so write is asked first and read second; the gh_cli token handed out is
// the same either way, so a read-only grant decides whether a credential is issued, not what
// the token can do.
func (b *CredentialBroker) GitCredential(ctx context.Context, id node.NodeIdentity, p node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
	resource, err := GitHubResourceFromCredentialRequest(p.Protocol, p.Host, p.Path)
	if err != nil {
		return node.CredentialResultPayload{}, fmt.Errorf("%w: %v", ErrDenied, err)
	}
	principals := make([]PrincipalRef, 0, 3)
	if p.ThreadID != "" {
		principals = append(principals, PrincipalRef{Type: PrincipalThread, ID: p.ThreadID})
	}
	if id.MachineID != "" {
		principals = append(principals, PrincipalRef{Type: PrincipalMachine, ID: id.MachineID})
	}
	purpose := p.Purpose
	if purpose == "" {
		purpose = "git-credential"
	}
	req := Request{
		WorkspaceID: id.WorkspaceID,
		Connector:   ConnectorGitHub,
		Resource:    resource,
		Action:      ActionWrite,
		Principals:  principals,
		Purpose:     purpose,
	}
	cred, err := b.Credential(ctx, req)
	if errors.Is(err, ErrDenied) {
		req.Action = ActionRead
		cred, err = b.Credential(ctx, req)
	}
	if err != nil {
		return node.CredentialResultPayload{}, err
	}
	out := node.CredentialResultPayload{Username: cred.Username, Password: cred.Secret}
	if cred.ExpiresAt != nil {
		out.ExpiresAt = cred.ExpiresAt.UTC().Format(time.RFC3339)
	}
	return out, nil
}
