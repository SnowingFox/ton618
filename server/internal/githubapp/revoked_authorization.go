package githubapp

import (
	"context"
	"errors"
)

// EndRevokedConnections handles GitHub's word that an account revoked the App (webhook
// github_app_authorization). GitHub is asked about each stored token first: the webhook can arrive
// after the person connected again, and that connection stays.
func (p *Platform) EndRevokedConnections(ctx context.Context, githubID int64) error {
	ids, err := p.db.UserIDsWithGitHubAccount(ctx, githubID)
	if err != nil {
		return err
	}
	var failed error
	for _, id := range ids {
		_, _, err := p.asUser(ctx, "", id, func(token string) error {
			_, err := p.FetchUser(ctx, token)
			return err
		})
		if errors.Is(err, ErrReauthorize) || errors.Is(err, ErrNoUserToken) {
			continue // ended now, or before
		}
		failed = errors.Join(failed, err)
	}
	return failed
}
