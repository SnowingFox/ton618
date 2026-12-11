package githubapp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/grants"
)

// BrokerSource adapts the platform to grants.GitHubAppTokens: "nothing applies" (no app, no
// installation for the repo, no sign-in, sign-in expired) becomes grants.ErrNoAccount so the
// GitHub connector falls back to the next source.
type BrokerSource struct{ P *Platform }

var _ grants.GitHubAppTokens = BrokerSource{}

// RepoToken mints an installation token for one repository.
func (s BrokerSource) RepoToken(ctx context.Context, workspaceID, ownerRepo string, write bool) (string, time.Time, int64, error) {
	t, inst, err := s.P.RepoToken(ctx, workspaceID, ownerRepo, write)
	switch {
	case errors.Is(err, ErrNotConfigured), errors.Is(err, db.ErrNotFound):
		return "", time.Time{}, 0, fmt.Errorf("%w: no GitHub App installation covers %s", grants.ErrNoAccount, ownerRepo)
	case IsStatus(err, 404, 422):
		// The installation lost the repository since the last sync.
		return "", time.Time{}, 0, fmt.Errorf("%w: the GitHub App installation can't reach %s", grants.ErrNoAccount, ownerRepo)
	case err != nil:
		return "", time.Time{}, 0, err
	}
	return t.Value, t.ExpiresAt, inst, nil
}

// UserToken returns a signed-in user's token (refreshed when needed).
func (s BrokerSource) UserToken(ctx context.Context, workspaceID, userID string) (string, time.Time, int64, string, error) {
	t, who, err := s.P.UserAccessToken(ctx, workspaceID, userID)
	switch {
	case errors.Is(err, ErrNoUserToken), errors.Is(err, ErrReauthorize), errors.Is(err, ErrNotConfigured):
		return "", time.Time{}, 0, "", fmt.Errorf("%w: %v", grants.ErrNoAccount, err)
	case err != nil:
		return "", time.Time{}, 0, "", err
	}
	return t.Value, t.ExpiresAt, who.ID, who.Login, nil
}
