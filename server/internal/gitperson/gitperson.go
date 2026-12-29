// Package gitperson carries whose Git access a piece of work uses (TON-371) through a context,
// from the turn or request that started it to the clone, fetch or snapshot build it leads to.
package gitperson

import (
	"context"
	"strings"
)

type key struct{}

// With records the ton618 user whose access to the Git host work under ctx uses ("" = nobody).
func With(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, key{}, strings.TrimSpace(userID))
}

// From is the user recorded by With, "" when none was.
func From(ctx context.Context) string {
	id, _ := ctx.Value(key{}).(string)
	return id
}

type causeKey struct{}

// WithCause records the person who is confirmed to have caused the work under ctx ("" = not known). Some Git hosts give their
// code only to that person.
func WithCause(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, causeKey{}, strings.TrimSpace(userID))
}

// CauseFrom is the person recorded by WithCause, "" when none was.
func CauseFrom(ctx context.Context) string {
	id, _ := ctx.Value(causeKey{}).(string)
	return id
}
