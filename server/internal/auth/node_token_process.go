package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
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
