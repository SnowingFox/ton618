package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/sandbox/agentkey"
)

// ErrOtherProcess: a sandbox's token belongs to the first agent process that connected with it (TON-436).
var ErrOtherProcess = errors.New("this token belongs to another agent process")

// sandboxTokenBind is how long a new token waits for its agent. The server gives up on a start before that and revokes
// it; this is for a server that is stopped during a start.
const sandboxTokenBind = 5 * time.Minute

// bindSandboxToken lets only one process use a sandbox's token. process is the id every agent makes for itself when it
// starts and keeps in memory, so after a lost connection, a wake and a restart of the server it is the same one. An agent
// from before TON-374 has none: its token is then for processes without an id.
func (s *Service) bindSandboxToken(ctx context.Context, row db.NodeTokenRow, process string) error {
	hash := HashSecret(process)
	if row.BoundTo == hash {
		return nil
	}
	its, err := s.store.BindNodeToken(ctx, row.ID, hash, s.now())
	switch {
	case errors.Is(err, db.ErrNotFound):
		return ErrRevoked
	case err != nil:
		return fmt.Errorf("%w: %w", node.ErrAuthUnavailable, err)
	case !its:
		return ErrOtherProcess
	}
	return nil
}

// LiveNodeTokens counts the tokens that can still register as nodeID, and twice one that two processes came with while it
// was new: more than one for a sandbox means that its agent has to be replaced.
func (s *Service) LiveNodeTokens(ctx context.Context, nodeID string) (int, error) {
	if s.store == nil {
		return 0, nil
	}
	return s.store.CountLiveNodeTokens(ctx, strings.TrimSpace(nodeID), s.now())
}

// AcceptSandboxNodeToken stores a token that root made in the sandbox (agentkey), so that it never travels to it.
func (s *Service) AcceptSandboxNodeToken(ctx context.Context, workspaceID, nodeID, sandboxID string, execution int64, ttl time.Duration, token string) error {
	if s.store == nil {
		return errors.New("auth: no token store")
	}
	if !agentkey.Valid(token) || strings.TrimSpace(sandboxID) == "" || nodeID != "sandbox-"+strings.TrimSpace(sandboxID) {
		return fmt.Errorf("%w: not a key for this sandbox", ErrInvalidInput)
	}
	return s.storeNodeToken(ctx, workspaceID, nodeID, "sandbox", sandboxID, execution, ttl, token)
}

func (s *Service) storeNodeToken(ctx context.Context, workspaceID, nodeID, kind, machineID string, generation int64, ttl time.Duration, secret string) error {
	now := s.now()
	row := db.NodeTokenRow{
		ID: uuid.NewString(), WorkspaceID: firstNonEmpty(workspaceID, s.workspaceID), NodeID: nodeID, Kind: kind,
		MachineID: strings.TrimSpace(machineID), Generation: generation, SecretHash: HashSecret(secret),
		Label: DisplayPrefix(secret), CreatedAt: now,
	}
	if ttl <= 0 && kind != "machine" {
		ttl = NodeTokenIdleTTL
	}
	if ttl > 0 {
		exp := now.Add(ttl)
		row.ExpiresAt = &exp
	}
	if kind == "sandbox" {
		until := now.Add(sandboxTokenBind)
		row.BindUntil = &until
	}
	if _, err := s.store.CreateNodeToken(ctx, row); err != nil {
		return err
	}
	return nil
}
