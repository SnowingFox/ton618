package githost

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// A server has one code provider (TON-534): the host whose repositories people pick, clone in the cloud and push to. Which one
// is a setting. Without one, projects are folders on people's own computers.

const (
	ProviderGitHub = "github"
	ProviderNone   = "none"
)

// CheckProvider reports a setting that names no host this server knows. more are the ids besides GitHub.
func CheckProvider(id string, more ...string) error {
	known := append(append([]string{ProviderGitHub}, more...), ProviderNone)
	if id == "" || slices.Contains(known, id) {
		return nil
	}
	return fmt.Errorf("TON618_CODE_PROVIDER is %q, and this server knows %s", id, strings.Join(known, ", "))
}

// Provider is the server's code provider, nil without one.
func (r *Registry) Provider() Host { return r.provider }

// HasGitHub reports whether GitHub is the provider. Only then this server asks it anything about code, or offers it.
func (r *Registry) HasGitHub() bool { return r.github != nil }

// Knows reports whether ref is on a host that this server works with. A project whose address isn't is a folder on one computer.
func (r *Registry) Knows(ref RepoRef) bool {
	_, not := r.For(ref).(*elsewhere)
	return !not
}

// TakesTokens reports whether people save tokens for other hosts here.
func (r *Registry) TakesTokens() bool { return r.rest == Host(r.tokens) }

// ProviderAccount is a person's account on the provider, the zero value without one.
func (r *Registry) ProviderAccount(ctx context.Context, auth AuthContext) (Account, error) {
	if r.provider == nil {
		return Account{}, nil
	}
	return r.provider.Account(ctx, auth, RepoRef{})
}
