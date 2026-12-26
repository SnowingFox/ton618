package auth

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type causeKey struct{}

// WithCause records the person who is confirmed to have caused what runs with ctx ("" = not known). How they were signed in
// is then not known: WithCauseOf says that too.
func WithCause(ctx context.Context, personID string) context.Context {
	return WithCauseOf(ctx, protocol.Cause{By: personID})
}

// WithCauseOf records who caused what runs with ctx, and how. A turn token that is issued with ctx carries it.
func WithCauseOf(ctx context.Context, c protocol.Cause) context.Context {
	return context.WithValue(ctx, causeKey{}, c.Checked())
}

// WithCauseNow is WithCauseOf for what can still get weaker: now is asked each time that ctx is.
func WithCauseNow(ctx context.Context, now func() protocol.Cause) context.Context {
	return context.WithValue(ctx, causeKey{}, now)
}

// CauseFrom is the person recorded by WithCause, "" when nobody is.
func CauseFrom(ctx context.Context) string { return CauseOf(ctx).By }

// CauseOf is what WithCauseOf or WithCauseNow recorded.
func CauseOf(ctx context.Context) protocol.Cause {
	switch c := ctx.Value(causeKey{}).(type) {
	case protocol.Cause:
		return c
	case func() protocol.Cause:
		return c().Checked()
	}
	return protocol.Cause{}
}

// CausedByItsUser reports whether the person a turn token acts for is confirmed to have caused the turn. False also
// means "not known": a caller that may only serve a person's own doing refuses then.
func (p Principal) CausedByItsUser() bool {
	return p.Kind == PrincipalTurn && p.CausedBy != "" && p.CausedBy == p.UserID
}

// Cause is who caused the turn of a turn token, and how. Every request reads it again, because it can get weaker while the
// turn runs. Empty for any other caller.
func (p Principal) Cause() protocol.Cause {
	if p.Kind != PrincipalTurn || p.CausedBy == "" {
		return protocol.Cause{}
	}
	return protocol.Cause{By: p.CausedBy, Via: p.CausedVia, Directly: p.CausedDirectly}
}

// SignIn is how the person behind p is signed in (TON-528), from the credential alone. Not known: the local owner, whose one
// secret the browser, the CLI and agents share, and every token of a turn or a computer.
func (p Principal) SignIn() protocol.SignIn {
	switch {
	case p.Kind != PrincipalUser:
		return protocol.SignInUnknown
	case p.APIKeyID != "":
		return protocol.SignInAPIKey
	case p.SessionID == "":
		return protocol.SignInUnknown
	}
	switch kind := protocol.SignIn(p.ClientKind); kind {
	case protocol.SignInWeb, protocol.SignInDesktop, protocol.SignInCLI:
		return kind
	}
	return protocol.SignInUnknown
}

func (p Principal) withCause(c protocol.Cause) Principal {
	p.CausedVia, p.CausedDirectly = c.Via, c.Directly
	return p
}

// WeakenTurnTokens gives the live tokens of a turn the cause that it has from now on. After an error one of them may still
// show the stronger one on another server.
func (s *Service) WeakenTurnTokens(ctx context.Context, turnID string, c protocol.Cause) error {
	if turnID == "" {
		return nil
	}
	changed := map[string]turnEntry{}
	s.turnMu.Lock()
	for hash, e := range s.turns {
		if e.p.TurnID == turnID {
			e.p = e.p.withCause(c)
			s.turns[hash] = e
			if !e.shared && s.now().Before(e.expires) {
				changed[hash] = e
			}
		}
	}
	s.turnMu.Unlock()
	if s.values == nil {
		return nil
	}
	for hash, e := range changed {
		raw, _ := json.Marshal(turnTokenRecord{Principal: e.p, ExpiresAt: e.expires})
		err := s.values.SetValue(ctx, turnTokenKVKey+hash, raw, e.expires.Sub(s.now()))
		s.turnMu.RLock()
		_, live := s.turns[hash]
		s.turnMu.RUnlock()
		if err != nil || !live { // not live: it was revoked meanwhile, and this must not bring it back
			err = s.values.DeleteValue(ctx, turnTokenKVKey+hash)
		}
		if err != nil {
			return fmt.Errorf("weaken a turn token: %w", err)
		}
	}
	return nil
}

// sharedCause is p, a token that another server issued, with the cause it has now. That server stores a weaker one in the
// shared store. When it isn't found there, how the person was signed in is not known any more.
func (s *Service) sharedCause(ctx context.Context, hash string, p Principal) Principal {
	var rec turnTokenRecord
	raw, found, err := s.values.GetValue(ctx, turnTokenKVKey+hash)
	if err != nil || !found || json.Unmarshal(raw, &rec) != nil || rec.Principal.TurnID != p.TurnID {
		return p.withCause(protocol.Cause{})
	}
	return p.withCause(rec.Principal.Cause())
}
