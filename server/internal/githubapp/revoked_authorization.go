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
		who, err := p.Person(ctx, "", id)
		if err == nil {
			_, err = who.User(ctx)
		}
		if errors.Is(err, ErrReauthorize) || errors.Is(err, ErrNoUserToken) || errors.Is(err, ErrAccountChanged) {
			continue // ended now or before, or another account by now
		}
		failed = errors.Join(failed, err)
	}
	return failed
}
