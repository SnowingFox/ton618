package auth_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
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
