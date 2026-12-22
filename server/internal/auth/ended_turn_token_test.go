package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TON-388: a command an agent left running keeps its turn's token. The token stays dead, and the
// answer says why for a day, also after the server restarted.
func TestEndedTurnTokenSaysTheTurnIsOver(t *testing.T) {
	ctx := context.Background()
	store, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Now().UTC()}
	server := func() *auth.Service {
		return auth.NewService(store, nil, config.Config{AuthMode: "jwt"}, auth.Options{Now: clk.now})
	}
	first := server()
	issue := func() string {
		tok, err := first.IssueTurnToken(ctx, "default", "th", "turn", "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	tok, never := issue(), auth.TurnTokenPrefix+"neverissued"
	if _, err := first.ResolveToken(ctx, tok); err != nil {
		t.Fatalf("running turn: %v", err)
	}
	first.RevokeTurnToken(ctx, tok)
	for name, svc := range map[string]*auth.Service{"same server": first, "after a restart": server()} {
		_, err := svc.ResolveToken(ctx, tok)
		if !errors.Is(err, auth.ErrTurnEnded) || !errors.Is(err, auth.ErrUnauthorized) || err.Error() != auth.TurnEndedMessage {
			t.Errorf("%s: %v, want the turn-ended answer", name, err)
		}
		if _, err := svc.ResolveToken(ctx, never); !errors.Is(err, auth.ErrInvalidToken) {
			t.Errorf("%s, a token nobody issued: %v", name, err)
		}
	}
	clk.add(24*time.Hour + time.Minute)
	if _, err := first.ResolveToken(ctx, tok); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("a day later: %v, want the plain answer", err)
	}
	first.RevokeTurnToken(ctx, issue()) // the next turn that ends cleans up
	var rows int
	if err := store.Pool().QueryRow(ctx, `SELECT count(*) FROM ended_turn_tokens WHERE token_hash = $1`, auth.HashSecret(tok)).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("rows kept after a day: %d, %v", rows, err)
	}
}

// slowHistory needs 250 ms to write down that a token ended, and notes how long it was given.
type slowHistory struct {
	*memStore
	given chan time.Duration
}

func (*slowHistory) TurnTokenEnded(context.Context, string, time.Time) (bool, error) {
	return false, nil
}

func (h *slowHistory) AddEndedTurnToken(ctx context.Context, _ string, _, _ time.Time) error {
	left := time.Duration(-1) // no limit
	if end, ok := ctx.Deadline(); ok {
		left = time.Until(end)
	}
	h.given <- left
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(250 * time.Millisecond):
		return nil
	}
}

type observedValues struct {
	*kv.Memory
	deleted chan error
}

func (v *observedValues) DeleteValue(ctx context.Context, key string) error {
	v.deleted <- ctx.Err()
	return v.Memory.DeleteValue(ctx, key)
}

// The note that a turn is over only changes a sentence. The shared copy of the token must be gone
// before it is written, and the note has a time limit of its own (review of #345).
func TestEndedTokenIsRevokedBeforeItIsRemembered(t *testing.T) {
	revokes := map[string]func(context.Context, *auth.Service, string){
		"turn ended":     func(ctx context.Context, s *auth.Service, tok string) { s.RevokeTurnToken(ctx, tok) },
		"member removed": func(ctx context.Context, s *auth.Service, _ string) { s.RevokeUserTurnTokens(ctx, "ws", "u") },
	}
	for name, revoke := range revokes {
		t.Run(name, func(t *testing.T) {
			h := &slowHistory{memStore: newMemStore(), given: make(chan time.Duration, 4)}
			v := &observedValues{Memory: kv.NewMemory(), deleted: make(chan error, 4)}
			svc := auth.NewService(h, v, config.Config{AuthMode: "jwt"}, auth.Options{})
			issue := func() string {
				tok, err := svc.IssueTurnTokenForUser(context.Background(), "ws", "u", "th", "turn", "", "", time.Hour)
				if err != nil {
					t.Fatal(err)
				}
				return tok
			}
			short, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
			defer cancel()
			revoke(short, svc, issue())
			if err := <-v.deleted; err != nil {
				t.Errorf("no time left to revoke the shared copy: %v", err)
			}
			<-h.given
			revoke(context.Background(), svc, issue())
			if left := <-h.given; left < 0 || left > 5*time.Second {
				t.Errorf("the note was given %v, want a short limit of its own", left)
			}
		})
	}
}
