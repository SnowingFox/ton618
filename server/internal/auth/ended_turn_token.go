package auth

import (
	"context"
	"errors"
	"strings"
	"time"
)

// A turn's token dies with the turn, but a command the agent left running (a dev server, a nohup
// job) keeps it. It stays dead for everything; for a day the answer says why (TON-388). Such a
// command never gets the next turn's token: that turn may belong to another person.

// TurnEndedMessage is what `ton`, git and any other caller show for an ended turn's token.
const TurnEndedMessage = "This turn is over, so its access has ended. Send the thread a message to continue."

const endedTurnTokenKept = 24 * time.Hour

// ErrTurnEnded rejects the token of a turn that is over. It is an ErrUnauthorized.
var ErrTurnEnded error = turnEndedError{}

type turnEndedError struct{}

func (turnEndedError) Error() string        { return TurnEndedMessage }
func (turnEndedError) Is(target error) bool { return target == ErrUnauthorized }

// UnauthorizedCode is the API error code of a 401 for err.
func UnauthorizedCode(err error) string {
	if errors.Is(err, ErrTurnEnded) {
		return "turn_ended"
	}
	return "unauthorized"
}

// endedTurnTokenStore is implemented by *db.DB. It is shared by all generations of the server, so
// the answer survives a restart and a hot reload.
type endedTurnTokenStore interface {
	AddEndedTurnToken(ctx context.Context, hash string, endedAt, keepAfter time.Time) error
	TurnTokenEnded(ctx context.Context, hash string, since time.Time) (bool, error)
}

// endedTurnTokenBudget is all the time the notes of one revocation may take.
const endedTurnTokenBudget = 2 * time.Second

// rememberEndedTurnTokens notes that these tokens ended. Only the wording of a 401 depends on it, so
// call it after everything that takes access away; it uses its own time, not what is left of ctx.
func (s *Service) rememberEndedTurnTokens(ctx context.Context, hashes ...string) {
	st, ok := s.store.(endedTurnTokenStore)
	if !ok || len(hashes) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), endedTurnTokenBudget)
	defer cancel()
	now := s.now()
	for _, h := range hashes {
		_ = st.AddEndedTurnToken(ctx, h, now, now.Add(-endedTurnTokenKept))
	}
}

// deadTurnTokenError is the reason for refusing a turn token nobody knows as live.
func (s *Service) deadTurnTokenError(ctx context.Context, hash string) error {
	if st, ok := s.store.(endedTurnTokenStore); ok {
		if ended, err := st.TurnTokenEnded(ctx, hash, s.now().Add(-endedTurnTokenKept)); err == nil && ended {
			return ErrTurnEnded
		}
	}
	return ErrInvalidToken
}

// RevokeTurnToken forgets a turn token (turn ended).
func (s *Service) RevokeTurnToken(ctx context.Context, token string) {
	token = strings.TrimSpace(token)
	if token == "" {
		return
	}
	hash := HashSecret(token)
	s.turnMu.Lock()
	delete(s.turns, hash)
	s.turnMu.Unlock()
	if s.values != nil {
		_ = s.values.DeleteValue(ctx, turnTokenKVKey+hash)
	}
	s.rememberEndedTurnTokens(ctx, hash)
}

// RevokeUserTurnTokens forgets the live turn tokens this instance minted for userID in
// workspaceID (they were removed from it). Turns still running on their behalf lose their
// gateway and `ton` access; new turns mint fresh tokens. Tokens another server instance
// minted live in its memory and expire with their turn (at most MaxTurnTokenTTL).
func (s *Service) RevokeUserTurnTokens(ctx context.Context, workspaceID, userID string) int {
	workspaceID, userID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return 0
	}
	var hashes []string
	s.turnMu.Lock()
	for h, e := range s.turns {
		if e.p.WorkspaceID == workspaceID && e.p.UserID == userID {
			hashes = append(hashes, h)
			delete(s.turns, h)
		}
	}
	s.turnMu.Unlock()
	if s.values != nil {
		for _, h := range hashes {
			_ = s.values.DeleteValue(ctx, turnTokenKVKey+h)
		}
	}
	s.rememberEndedTurnTokens(ctx, hashes...)
	return len(hashes)
}
