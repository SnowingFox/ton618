package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// BotIdentity is the git author identity of the platform GitHub App's bot user
// (`<slug>[bot]`), used when agents push as the workspace App (TON-348). GitHub attributes a
// commit to the bot when its email is the bot user's noreply address.
type BotIdentity struct {
	Login string `json:"login"` // "<slug>[bot]"
	ID    int64  `json:"id"`    // the bot user's id (not the app id)
	Name  string `json:"name"`  // what git writes as author/committer name
	Email string `json:"email"` // <id>+<slug>[bot]@users.noreply.github.com
}

// botIdentityCache remembers the bot user per app slug (it never changes for a slug).
type botIdentityCache struct {
	mu     sync.Mutex
	bySlug map[string]BotIdentity
}

var botIdentities = botIdentityCache{bySlug: map[string]BotIdentity{}}

// BotNoReplyEmail is GitHub's noreply commit address for an App's bot user.
func BotNoReplyEmail(id int64, login string) string {
	return fmt.Sprintf("%d+%s@users.noreply.github.com", id, login)
}

// BotIdentity resolves the App's bot user (GET /users/<slug>[bot], public). The answer is
// cached per slug. An error means no identity applies: callers then leave git's identity alone.
func (p *Platform) BotIdentity(ctx context.Context) (BotIdentity, error) {
	a, err := p.loadApp(ctx)
	if err != nil {
		return BotIdentity{}, err
	}
	slug := strings.TrimSpace(a.row.Slug)
	if slug == "" {
		return BotIdentity{}, errors.New("the GitHub App has no slug")
	}
	key := p.api + "\x00" + slug
	botIdentities.mu.Lock()
	if b, ok := botIdentities.bySlug[key]; ok {
		botIdentities.mu.Unlock()
		return b, nil
	}
	botIdentities.mu.Unlock()

	login := slug + "[bot]"
	var u struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
	}
	if err := p.call(ctx, http.MethodGet, p.api+"/users/"+url.PathEscape(login), "", nil, &u); err != nil {
		return BotIdentity{}, err
	}
	if u.ID <= 0 {
		return BotIdentity{}, fmt.Errorf("github returned no id for %s", login)
	}
	if strings.TrimSpace(u.Login) != "" {
		login = u.Login
	}
	b := BotIdentity{Login: login, ID: u.ID, Name: login, Email: BotNoReplyEmail(u.ID, login)}
	botIdentities.mu.Lock()
	botIdentities.bySlug[key] = b
	botIdentities.mu.Unlock()
	return b, nil
}
