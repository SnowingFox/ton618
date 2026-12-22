package githubapp

import (
	"context"
	"errors"
	"net/http"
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
		tok, who, err := p.UserAccessToken(ctx, "", id)
		if errors.Is(err, ErrReauthorize) || errors.Is(err, ErrNoUserToken) {
			continue // already ended
		}
		if err == nil {
			_, err = p.FetchUser(ctx, tok.Value)
		}
		if IsStatus(err, http.StatusUnauthorized) {
			p.endUserConnection(ctx, "", id, who, tok.Value)
			continue
		}
		failed = errors.Join(failed, err)
	}
	return failed
}
