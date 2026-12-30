// Package githubstub is a GitHub API stand-in for tests that enforces the rule personal Git
// access relies on (TON-371): a GitHub App user token reaches a repository only when BOTH the
// person and the App reach it. Public repositories stay readable by anyone.
//
// Where GitHub's documentation is silent the stub takes the harsher reading, so code that works
// here doesn't depend on the kinder one: refreshing a user token also ends the tokens scoped
// from it, and a user token can't write to a public repository the App isn't installed on.
package githubstub

import (
	"crypto/rsa"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Perm is a person's own permission on a repository.
type Perm string

const (
	Read  Perm = "read"
	Write Perm = "write"
)

// Repo is a repository and who can reach it on GitHub.
type Repo struct {
	FullName      string
	Private       bool
	DefaultBranch string          // default "main"
	Access        map[string]Perm // login -> permission
	Files         map[string]string
	Issues        []string // titles
}

// Installation is the App installed on an account.
type Installation struct {
	ID          int64
	Account     string
	AccountType string   // User | Organization
	Selection   string   // all | selected
	Repos       []string // full names when selected
	Suspended   bool
}

// InstallRequest is a member's request to install the App on an organization.
type InstallRequest struct{ Account, Requester string }

type token struct {
	login        string // user tokens
	installation int64  // installation tokens
	parent       string // scoped tokens: the user token they came from
	repos        map[string]bool
	perms        map[string]string
	expires      time.Time
	made, used   int // on the stub's clock; used 0 = never
}

// Kinder answers questions GitHub's documentation leaves open. The zero value is the harsher answer
// to each, and code has to work with both.
type Kinder struct {
	ScopedOutliveRefresh bool // refreshing a user token doesn't end the tokens scoped from it
	RefreshOutlivesToken bool // a refresh token still works after GitHub ended its access token
	PublicWithoutApp     bool // a user token can be scoped and write to a public repository without the App
}

// GitHub is the stub's state. Configure it before serving; every method is safe for concurrent use.
type GitHub struct {
	ClientID, ClientSecret string
	// Permissions the App holds.
	Permissions map[string]string
	Kinder      Kinder

	pub *rsa.PublicKey

	mu        sync.Mutex
	users     map[string]int64
	repos     map[string]Repo
	installs  []Installation
	requests  []InstallRequest
	tokens    map[string]*token
	refresh   map[string]grant // refresh token -> what it was issued with
	limit     int              // tokens one person may have (0 = any number)
	clock     int
	codes     map[string]string // OAuth code -> login
	pulls     []Pull
	watched   map[string]map[string]any // "owner/name#1" -> what GraphQL answers
	diffs     map[string]PullDiff       // "owner/name#1" -> what REST answers about one pull request
	calls     []string
	answers   map[string]fixedAnswer
	narrowed  map[string]bool // every token narrowed to repositories
	scoped    []map[string]any
	refreshes int

	holdFor  time.Duration
	holdN    int
	inFlight int
	released chan struct{}
}

type grant struct{ access, login string }

// Pull is a pull request opened through the stub, with whose token opened it.
type Pull struct {
	Repo, Head, Base, Title, Body string
	Author                        string
	Number                        int
}

// New builds an empty stub that verifies App JWTs with pub.
func New(pub *rsa.PublicKey) *GitHub {
	return &GitHub{ClientID: "Iv1.stub", ClientSecret: "stub-secret", pub: pub,
		Permissions: map[string]string{"contents": "write", "pull_requests": "write", "issues": "write", "metadata": "read",
			"checks": "read", "statuses": "read", "workflows": "write", "administration": "write"},
		users: map[string]int64{}, repos: map[string]Repo{}, tokens: map[string]*token{}, refresh: map[string]grant{}, codes: map[string]string{}}
}

func key(repo string) string { return strings.ToLower(repo) }

// AddUser registers a GitHub account.
func (g *GitHub) AddUser(login string, id int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.users[login] = id
}

// SetRepo adds or replaces a repository.
func (g *GitHub) SetRepo(r Repo) {
	if r.DefaultBranch == "" {
		r.DefaultBranch = "main"
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.repos[key(r.FullName)] = r
}

// SetInstallations replaces the App's installations.
func (g *GitHub) SetInstallations(list ...Installation) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.installs = list
}

// SetInstallRequests replaces the open requests to install the App.
func (g *GitHub) SetInstallRequests(list ...InstallRequest) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests = list
}

// IssueUserToken signs login in and returns their access and refresh token.
func (g *GitHub) IssueUserToken(login string, ttl time.Duration) (access, refresh string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.issueLocked(login, ttl)
}

// IssueCode returns an OAuth code that exchanges to login's tokens.
func (g *GitHub) IssueCode(login string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	c := "code_" + random()
	g.codes[c] = login
	return c
}

func (g *GitHub) issueLocked(login string, ttl time.Duration) (string, string) {
	access, refresh := "ghu_"+random(), "ghr_"+random()
	g.addLocked(access, &token{login: login, expires: time.Now().Add(ttl)})
	g.refresh[refresh] = grant{access: access, login: login}
	return access, refresh
}

// LimitTokens sets how many tokens one person may have before GitHub ends an older one.
func (g *GitHub) LimitTokens(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.limit = n
}

// addLocked adds a token and applies the documented limit: beyond it GitHub ends the least recently
// used token, or the oldest one when none was used. Whether scoped tokens count is not documented:
// here they do, and so does the token they come from.
func (g *GitHub) addLocked(value string, t *token) {
	g.clock++
	t.made = g.clock
	for g.limit > 0 && t.login != "" {
		n, oldest, unused := 0, "", ""
		for v, old := range g.tokens {
			if old.login != t.login {
				continue
			}
			n++
			switch {
			case old.used == 0:
				if unused == "" || old.made < g.tokens[unused].made {
					unused = v
				}
			case oldest == "" || old.used < g.tokens[oldest].used:
				oldest = v
			}
		}
		if n < g.limit {
			break
		}
		if oldest == "" {
			oldest = unused
		}
		delete(g.tokens, oldest)
	}
	g.tokens[value] = t
}

// End ends one token, as GitHub does when a person has too many.
func (g *GitHub) End(value string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.tokens, value)
}

func (g *GitHub) useLocked(t *token) {
	g.clock++
	t.used = g.clock
}

// endLocked ends a user token and everything scoped from it.
func (g *GitHub) endLocked(access string) {
	delete(g.tokens, access)
	if g.Kinder.ScopedOutliveRefresh {
		return
	}
	for v, t := range g.tokens {
		if t.parent == access {
			delete(g.tokens, v)
		}
	}
}

// Revoke ends every token of login, as "Revoke" on github.com does.
func (g *GitHub) Revoke(login string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for v, t := range g.tokens {
		if t.login == login {
			delete(g.tokens, v)
		}
	}
	for r, a := range g.refresh {
		if a.login == login {
			delete(g.refresh, r)
		}
	}
}

// installationFor is the live installation covering repo (nil when none does).
func (g *GitHub) installationFor(repo string) *Installation {
	owner, _, _ := strings.Cut(repo, "/")
	for i := range g.installs {
		in := &g.installs[i]
		if in.Suspended || !strings.EqualFold(in.Account, owner) {
			continue
		}
		if in.Selection != "selected" {
			return in
		}
		for _, r := range in.Repos {
			if strings.EqualFold(r, repo) {
				return in
			}
		}
	}
	return nil
}

// Allowed is the HTTP status git or the API answers for a request on repo with this token value
// ("" = no credentials): 200, 401 (dead token), 403 (visible, not permitted) or 404.
func (g *GitHub) Allowed(value, repo string, need Perm, permission string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.allowedLocked(value, repo, need, permission)
}

func (g *GitHub) allowedLocked(value, repo string, need Perm, permission string) int {
	r, exists := g.repos[key(repo)]
	publicRead := exists && !r.Private && need == Read
	if value == "" {
		if publicRead {
			return http.StatusOK
		}
		return http.StatusNotFound
	}
	t := g.tokens[value]
	if t == nil || !time.Now().Before(t.expires) {
		return http.StatusUnauthorized
	}
	g.useLocked(t)
	if !exists {
		return http.StatusNotFound
	}
	if publicRead {
		return http.StatusOK
	}
	hidden := http.StatusNotFound
	if !r.Private {
		hidden = http.StatusForbidden
	}
	in := g.installationFor(r.FullName)
	if in == nil && !r.Private && g.Kinder.PublicWithoutApp {
		in = &Installation{}
	}
	if in == nil || (t.repos != nil && !t.repos[key(repo)]) {
		return hidden
	}
	if t.installation != 0 {
		if t.installation != in.ID {
			return hidden
		}
	} else {
		own := r.Access[t.login]
		if own == "" && r.Private {
			return http.StatusNotFound
		}
		if need == Write && own != Write {
			return http.StatusForbidden
		}
	}
	perms := g.Permissions
	if t.perms != nil {
		perms = t.perms
	}
	if perms[permission] == "" || (need == Write && perms[permission] != "write") {
		return http.StatusForbidden
	}
	return http.StatusOK
}

// Owner says whose token value is: a login, "app" for an installation token, "" when unknown.
func (g *GitHub) Owner(value string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch t := g.tokens[value]; {
	case t == nil:
		return ""
	case t.installation != 0:
		return "app"
	default:
		return t.login
	}
}

// Scoped reports whether value is a token narrowed to repositories, also after GitHub ended it.
func (g *GitHub) Scoped(value string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.narrowed[value]
}

// Calls lists every request as "METHOD /path".
func (g *GitHub) Calls() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.calls...)
}

// ScopedRequests are the bodies sent to the scoped-token endpoint, without the token.
func (g *GitHub) ScopedRequests() []map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]map[string]any(nil), g.scoped...)
}

// Pulls lists the pull requests opened so far.
func (g *GitHub) Pulls() []Pull {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]Pull(nil), g.pulls...)
}

// Refreshes counts refresh requests, accepted or not.
func (g *GitHub) Refreshes() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.refreshes
}

// HoldRefreshes keeps refresh requests waiting until n are in flight, or for at most d, so a
// test can make two servers refresh at the same moment.
func (g *GitHub) HoldRefreshes(n int, d time.Duration) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.holdN, g.holdFor, g.inFlight, g.released = n, d, 0, make(chan struct{})
}
