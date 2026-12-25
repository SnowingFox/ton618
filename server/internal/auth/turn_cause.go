package auth

import (
	"context"
	"strings"
)

type causeKey struct{}

// WithCause records the person who is confirmed to have caused what runs with ctx ("" = not known). A turn token
// that is issued with ctx carries it (Principal.CausedBy).
func WithCause(ctx context.Context, personID string) context.Context {
	return context.WithValue(ctx, causeKey{}, strings.TrimSpace(personID))
}

// CauseFrom is the person recorded by WithCause, "" when nobody is.
func CauseFrom(ctx context.Context) string {
	v, _ := ctx.Value(causeKey{}).(string)
	return v
}

// CausedByItsUser reports whether the person a turn token acts for is confirmed to have caused the turn. False also
// means "not known": a caller that may only serve a person's own doing refuses then.
func (p Principal) CausedByItsUser() bool {
	return p.Kind == PrincipalTurn && p.CausedBy != "" && p.CausedBy == p.UserID
}
