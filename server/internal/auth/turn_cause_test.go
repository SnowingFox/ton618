package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A sign-in is what the credential says, and not known when that says nothing (TON-528).
func TestTheSignInComesFromTheCredential(t *testing.T) {
	for name, tc := range map[string]struct {
		p    Principal
		want protocol.SignIn
	}{
		"a browser":                 {Principal{Kind: PrincipalUser, SessionID: "s", ClientKind: "web"}, protocol.SignInWeb},
		"the desktop app":           {Principal{Kind: PrincipalUser, SessionID: "s", ClientKind: "desktop"}, protocol.SignInDesktop},
		"the CLI":                   {Principal{Kind: PrincipalUser, SessionID: "s", ClientKind: "cli"}, protocol.SignInCLI},
		"an API key":                {Principal{Kind: PrincipalUser, APIKeyID: "k", ClientKind: "web"}, protocol.SignInAPIKey},
		"a session without a kind":  {Principal{Kind: PrincipalUser, SessionID: "s"}, protocol.SignInUnknown},
		"a session of another kind": {Principal{Kind: PrincipalUser, SessionID: "s", ClientKind: "chat"}, protocol.SignInUnknown},
		"no session":                {Principal{Kind: PrincipalUser, ClientKind: "web"}, protocol.SignInUnknown},
		"the local owner":           {Principal{Kind: PrincipalLocalOwner, SessionID: "s", ClientKind: "web"}, protocol.SignInUnknown},
		"a turn token":              {Principal{Kind: PrincipalTurn, SessionID: "s", ClientKind: "web", CausedVia: protocol.SignInWeb}, protocol.SignInUnknown},
	} {
		if got := tc.p.SignIn(); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// hookedKV calls onSet before it stores a value.
type hookedKV struct {
	*kv.Memory
	onSet func() error
}

func (h *hookedKV) SetValue(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	if h.onSet != nil {
		if err := h.onSet(); err != nil {
			return err
		}
	}
	return h.Memory.SetValue(ctx, key, value, ttl)
}

var webCause = protocol.Cause{By: "alice", Via: protocol.SignInWeb, Directly: true}

func causeOfToken(t *testing.T, s *Service, token string) protocol.Cause {
	t.Helper()
	p, err := s.ResolveToken(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return p.Cause()
}

// Every live token of a turn gets the weaker cause, also on another server that has used it before. Other turns keep theirs.
func TestAWeakerCauseReachesEveryTokenOfTheTurn(t *testing.T) {
	ctx, shared := context.Background(), kv.NewMemory()
	mine, other := NewService(nil, shared, config.Config{AuthMode: "jwt"}, Options{}), NewService(nil, shared, config.Config{AuthMode: "jwt"}, Options{})
	issue := func(turnID string) string {
		tok, err := mine.IssueTurnTokenForUser(WithCauseOf(ctx, webCause), "ws", "alice", "thr", turnID, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	first, second, elsewhere := issue("turn"), issue("turn"), issue("another turn")
	for _, tok := range []string{first, second, elsewhere} {
		for _, s := range []*Service{mine, other} {
			if got := causeOfToken(t, s, tok); got != webCause {
				t.Fatalf("a new token says %+v", got)
			}
		}
	}
	weaker := protocol.Cause{By: "alice", Via: protocol.SignInCLI}
	if err := mine.WeakenTurnTokens(ctx, "turn", weaker); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]*Service{"this server": mine, "another one": other} {
		if a, b, c := causeOfToken(t, s, first), causeOfToken(t, s, second), causeOfToken(t, s, elsewhere); a != weaker || b != weaker || c != webCause {
			t.Errorf("%s: %+v and %+v, the other turn %+v", name, a, b, c)
		}
	}
	// Another server that can't read it any more doesn't go on with what it knew.
	if err := shared.DeleteValue(ctx, turnTokenKVKey+HashSecret(elsewhere)); err != nil {
		t.Fatal(err)
	}
	if got := causeOfToken(t, other, elsewhere); got.Via != protocol.SignInUnknown || got.Directly {
		t.Errorf("not found any more: %+v", got)
	}
}

// A token that is revoked while its weaker cause is stored doesn't come back with it.
func TestAWeakerCauseBringsNoRevokedTokenBack(t *testing.T) {
	ctx, values := context.Background(), &hookedKV{Memory: kv.NewMemory()}
	mine, other := NewService(nil, values, config.Config{AuthMode: "jwt"}, Options{}), NewService(nil, values, config.Config{AuthMode: "jwt"}, Options{})
	tok, err := mine.IssueTurnTokenForUser(WithCauseOf(ctx, webCause), "ws", "alice", "thr", "turn", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	values.onSet = func() error { mine.RevokeTurnToken(ctx, tok); return nil }
	if err := mine.WeakenTurnTokens(ctx, "turn", webCause.Follows()); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]*Service{"this server": mine, "another one": other} {
		if _, err := s.ResolveToken(ctx, tok); err == nil {
			t.Errorf("%s still takes the revoked token", name)
		}
	}
}

// When the shared store takes no new value, another server no longer finds the stronger one there.
func TestAWeakerCauseThatCantBeSharedLeavesNoStrongerOne(t *testing.T) {
	ctx, values := context.Background(), &hookedKV{Memory: kv.NewMemory()}
	mine, other := NewService(nil, values, config.Config{AuthMode: "jwt"}, Options{}), NewService(nil, values, config.Config{AuthMode: "jwt"}, Options{})
	tok, err := mine.IssueTurnTokenForUser(WithCauseOf(ctx, webCause), "ws", "alice", "thr", "turn", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	causeOfToken(t, other, tok) // it knows the token from now on
	values.onSet = func() error { return errors.New("full") }
	if err := mine.WeakenTurnTokens(ctx, "turn", webCause.Follows()); err != nil {
		t.Fatal(err)
	}
	if got := causeOfToken(t, other, tok); got.Via != protocol.SignInUnknown || got.Directly {
		t.Errorf("another server: %+v", got)
	}
	if got := causeOfToken(t, mine, tok); got != webCause.Follows() {
		t.Errorf("this server: %+v", got)
	}
}

// What asks for the cause of a call later gets the one of that moment.
func TestACauseIsAskedForWhenItIsNeeded(t *testing.T) {
	now := webCause
	ctx := WithCauseNow(context.Background(), func() protocol.Cause { return now })
	if got := CauseOf(ctx); got != webCause || CauseFrom(ctx) != "alice" {
		t.Errorf("at first: %+v", got)
	}
	now = protocol.Cause{By: "alice", Via: protocol.SignInCLI}
	if got := CauseOf(ctx); got != now {
		t.Errorf("later: %+v, want %+v", got, now)
	}
	now = protocol.Cause{Via: protocol.SignInWeb, Directly: true}
	if got := CauseOf(ctx); got != (protocol.Cause{}) {
		t.Errorf("of nobody: %+v", got)
	}
}
