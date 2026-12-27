package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// DefaultGitHubTrigger is the word that summons a bot from an issue or pull request.
const DefaultGitHubTrigger = "@ton618"

const (
	defaultGitHubPoll = 45 * time.Second
	minGitHubPoll     = 15 * time.Second
	maxGitHubBackoff  = 10 * time.Minute
	// githubCommentLimit keeps each reply under GitHub's 65,536-character comment limit.
	githubCommentLimit = 60000
	githubPageSize     = 100
)

var (
	githubRepoRe    = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	githubMarkerRe  = regexp.MustCompile(`<!--\s*ton618:bot=`)
	issueNumberTail = regexp.MustCompile(`/issues/(\d+)$`)
)

// GitHubMarker is the hidden marker appended to every bot reply. Comments carrying any ton618
// marker are never treated as triggers, so a bot cannot answer itself.
func GitHubMarker(botID string) string {
	return "<!-- ton618:bot=" + botID + " -->"
}

// HasGitHubMarker reports whether body was written by a ton618 bot.
func HasGitHubMarker(body string) bool { return githubMarkerRe.MatchString(body) }

// NormalizeGitHubRepo accepts "owner/repo", "github.com/owner/repo" or a GitHub URL.
func NormalizeGitHubRepo(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimSuffix(s, "/")
	for _, p := range []string{"https://github.com/", "http://github.com/", "github.com/", "git@github.com:"} {
		if strings.HasPrefix(strings.ToLower(s), p) {
			s = s[len(p):]
			break
		}
	}
	if parts := strings.Split(s, "/"); len(parts) > 2 {
		s = parts[0] + "/" + parts[1]
	}
	if !githubRepoRe.MatchString(s) {
		return "", false
	}
	return s, true
}

// --- gh runner ---

// TargetGH runs `gh` on an execution target (the server host's local target in production).
type TargetGH struct {
	Resolve func() (target.ExecutionTarget, error)
}

// ErrNoHostGH: a multi-tenant server has no host `gh` for GitHub bot connectors.
var ErrNoHostGH = errors.New("gh on a device is off on a multi-user server; use the GitHub App")

// ErrNoGitHub: GitHub isn't this server's code provider (TON-534).
var ErrNoGitHub = errors.New("this server doesn't work with GitHub")

// NoGH is the GHRunner of a server without GitHub.
type NoGH struct{}

func (NoGH) Run(context.Context, []string, []byte) (string, error) { return "", ErrNoGitHub }

// HostGH is the TargetGH of the server: `gh` on the server's default node. multiTenant (jwt
// mode) turns it off (TON-114 / TON-119): every node there is some tenant's device or the
// operator's host, so a GitHub connector of one workspace would poll private repositories and
// post comments as whoever's gh is logged in on that device.
func HostGH(lookup node.NodeLookup, multiTenant bool) *TargetGH {
	return &TargetGH{Resolve: func() (target.ExecutionTarget, error) {
		if multiTenant {
			return nil, ErrNoHostGH
		}
		rt, err := node.ResolveNode(lookup, "")
		if err != nil {
			return nil, err
		}
		return rt.Target(protocol.ExecutionTarget{ID: rt.Info().ID, Kind: protocol.TargetKindLocal})
	}}
}

// Run executes `gh <args>` with prompts disabled and returns stdout.
func (g *TargetGH) Run(ctx context.Context, args []string, stdin []byte) (string, error) {
	if g == nil || g.Resolve == nil {
		return "", errors.New("gh is unavailable: no local target")
	}
	tgt, err := g.Resolve()
	if err != nil {
		return "", fmt.Errorf("gh is unavailable: %w", err)
	}
	if testing.Testing() {
		return "", errRealServiceInTest
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{
		Command: "gh",
		Args:    args,
		Stdin:   stdin,
		Timeout: 40 * time.Second,
		Env: map[string]string{
			"GH_PROMPT_DISABLED":    "1",
			"GH_NO_UPDATE_NOTIFIER": "1",
			"NO_COLOR":              "1",
		},
	})
	if err != nil {
		return "", fmt.Errorf("gh %s: %w", strings.Join(args[:min(len(args), 2)], " "), err)
	}
	if res.ExitCode != 0 {
		msg := firstLine(res.Stderr)
		if msg == "" {
			msg = firstLine(res.Stdout)
		}
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", res.ExitCode)
		}
		return res.Stdout, fmt.Errorf("gh %s: %s", strings.Join(args[:min(len(args), 2)], " "), msg)
	}
	return res.Stdout, nil
}

func (m *Manager) gh() (GHRunner, error) {
	if m.deps.GH == nil {
		return nil, errors.New("gh is not configured on this server")
	}
	return m.deps.GH, nil
}

func ghLogin(ctx context.Context, gh GHRunner) (string, error) {
	out, err := gh.Run(ctx, []string{"api", "user", "--jq", ".login"}, nil)
	if err != nil {
		return "", err
	}
	login := strings.TrimSpace(firstLine(out))
	if login == "" {
		return "", errors.New("gh returned no login: run `gh auth login`")
	}
	return login, nil
}

// --- GitHub API shapes ---

type ghUser struct {
	ID    int64  `json:"id"`
	Login string `json:"login"`
	Type  string `json:"type"`
}

type ghIssue struct {
	ID          int64           `json:"id"`
	Number      int             `json:"number"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	HTMLURL     string          `json:"html_url"`
	User        ghUser          `json:"user"`
	PullRequest json.RawMessage `json:"pull_request"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

func (i ghIssue) isPR() bool {
	return len(i.PullRequest) > 0 && string(i.PullRequest) != "null"
}

type ghComment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	IssueURL  string    `json:"issue_url"`
	User      ghUser    `json:"user"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// githubState is persisted in connectors.state: the poll cursor (GitHub `since`) per repo.
type githubState struct {
	Login string               `json:"login,omitempty"`
	Repos map[string]time.Time `json:"repos,omitempty"`
}

// --- Runner ---

type githubRunner struct {
	m    *Manager
	conn protocol.Connector
	cfg  protocol.GitHubConnectorConfig

	gh      GHRunner
	login   string
	repos   []string
	trigger string
	allowed map[string]bool
	state   githubState
	ignored string // the last mention that didn't count, and why
	now     func() time.Time
}

func (r *githubRunner) run(ctx context.Context, rep *reporter) error {
	gh, err := r.m.gh()
	if err != nil {
		return err
	}
	r.gh = gh
	if r.now == nil {
		r.now = time.Now
	}
	if err := r.setup(ctx); err != nil {
		return err
	}
	interval := time.Duration(r.cfg.PollIntervalSec) * time.Second
	if interval <= 0 {
		interval = defaultGitHubPoll
	}
	if interval < minGitHubPoll {
		interval = minGitHubPoll
	}
	rep.running(r.notice())
	wait := time.Duration(0)
	failures := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		if err := r.pollAll(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			failures++
			wait = interval * time.Duration(1<<min(failures, 5))
			if wait > maxGitHubBackoff {
				wait = maxGitHubBackoff
			}
			rep.set(protocol.ConnectorStatusError, err.Error())
			continue
		}
		failures = 0
		wait = interval
		rep.running(r.notice())
	}
}

// setup validates config, learns the gh login, and loads (or starts) the poll cursors.
func (r *githubRunner) setup(ctx context.Context) error {
	for _, raw := range r.cfg.Repos {
		repo, ok := NormalizeGitHubRepo(raw)
		if !ok {
			return fmt.Errorf("invalid repository %q (use owner/repo)", raw)
		}
		r.repos = append(r.repos, repo)
	}
	r.repos = normalizeList(r.repos)
	if len(r.repos) == 0 {
		return errors.New("add at least one repository (owner/repo)")
	}
	r.trigger = strings.TrimSpace(r.cfg.TriggerWord)
	if r.trigger == "" {
		r.trigger = DefaultGitHubTrigger
	}
	login, err := ghLogin(ctx, r.gh)
	if err != nil {
		return err
	}
	r.login = login
	r.allowed = make(map[string]bool)
	for _, l := range normalizeList(r.cfg.AllowedLogins) {
		r.allowed[strings.ToLower(strings.TrimPrefix(l, "@"))] = true
	}

	if len(r.conn.State) > 0 {
		_ = json.Unmarshal(r.conn.State, &r.state)
	}
	if r.state.Repos == nil {
		r.state.Repos = make(map[string]time.Time)
	}
	start := r.now().UTC().Add(-time.Minute)
	changed := r.state.Login != login
	r.state.Login = login
	for _, repo := range r.repos {
		if _, ok := r.state.Repos[repo]; !ok {
			r.state.Repos[repo] = start // new repos start now: history is never replayed
			changed = true
		}
	}
	if changed {
		r.saveState(ctx)
	}
	return nil
}

func (r *githubRunner) notice() string {
	logins := make([]string, 0, len(r.allowed))
	for l := range r.allowed {
		logins = append(logins, l)
	}
	sort.Strings(logins)
	from := "members with a connected GitHub account"
	if len(logins) > 0 {
		from = strings.Join(logins, ", ") + " (once connected)"
	}
	return fmt.Sprintf("Polling %s as %s for %q from %s.%s", strings.Join(r.repos, ", "), r.login, r.trigger, from, r.ignored)
}

func (r *githubRunner) saveState(ctx context.Context) {
	b, err := json.Marshal(r.state)
	if err != nil {
		return
	}
	if err := r.m.deps.Store.UpdateConnectorState(ctx, r.conn.ID, b); err != nil {
		r.m.log.Printf("connector %s: save github cursor: %s", r.conn.ID, errkind.Of(err))
	}
}

func (r *githubRunner) pollAll(ctx context.Context) error {
	var errs []string
	for _, repo := range r.repos {
		if err := r.pollRepo(ctx, repo); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, repo+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// githubItem is one trigger candidate (a new issue/PR body or a comment) in a poll.
type githubItem struct {
	externalID string
	issue      ghIssue
	author     string
	authorID   int64
	body       string
	url        string
	isComment  bool
	at         time.Time
	updatedAt  time.Time
}

// pollRepo fetches issues and comments updated since the repo cursor, delivers the triggering
// ones in order, and advances the cursor (never past an item that failed to deliver).
func (r *githubRunner) pollRepo(ctx context.Context, repo string) error {
	since := r.state.Repos[repo]
	sinceStr := since.UTC().Format(time.RFC3339)

	var issues []ghIssue
	if err := r.getJSON(ctx, fmt.Sprintf("repos/%s/issues?state=all&sort=updated&direction=asc&per_page=%d&since=%s", repo, githubPageSize, url.QueryEscape(sinceStr)), &issues); err != nil {
		return err
	}
	var comments []ghComment
	if err := r.getJSON(ctx, fmt.Sprintf("repos/%s/issues/comments?sort=updated&direction=asc&per_page=%d&since=%s", repo, githubPageSize, url.QueryEscape(sinceStr)), &comments); err != nil {
		return err
	}

	byNumber := make(map[int]ghIssue, len(issues))
	next := since
	var items []githubItem
	for _, is := range issues {
		byNumber[is.Number] = is
		if is.UpdatedAt.After(next) {
			next = is.UpdatedAt
		}
		if is.CreatedAt.Before(since) {
			continue // an old issue that got new activity: only its new comments can trigger
		}
		items = append(items, githubItem{
			externalID: "gh:issue:" + strconv.FormatInt(is.ID, 10),
			issue:      is,
			author:     is.User.Login,
			authorID:   is.User.ID,
			body:       strings.TrimSpace(is.Title + "\n\n" + is.Body),
			url:        is.HTMLURL,
			at:         is.CreatedAt,
			updatedAt:  is.UpdatedAt,
		})
	}
	for _, c := range comments {
		if c.UpdatedAt.After(next) {
			next = c.UpdatedAt
		}
		m := issueNumberTail.FindStringSubmatch(c.IssueURL)
		if m == nil {
			continue
		}
		num, _ := strconv.Atoi(m[1])
		items = append(items, githubItem{
			externalID: "gh:comment:" + strconv.FormatInt(c.ID, 10),
			issue:      ghIssue{Number: num},
			author:     c.User.Login,
			authorID:   c.User.ID,
			body:       c.Body,
			url:        c.HTMLURL,
			isComment:  true,
			at:         c.CreatedAt,
			updatedAt:  c.UpdatedAt,
		})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })

	var failedAt *time.Time
	retry := func(it githubItem) {
		t := it.updatedAt
		failedAt = earliest(failedAt, &t)
	}
	for _, it := range items {
		if !r.triggers(it) {
			continue
		}
		if it.isComment {
			parent, ok := byNumber[it.issue.Number]
			if !ok {
				if err := r.getJSON(ctx, fmt.Sprintf("repos/%s/issues/%d", repo, it.issue.Number), &parent); err != nil {
					retry(it)
					continue
				}
				byNumber[parent.Number] = parent
			}
			it.issue = parent
		}
		to, counts, err := r.route(ctx, repo, it)
		if err != nil {
			r.m.log.Printf("connector %s: route %s: %s", r.conn.ID, it.externalID, errkind.Of(err))
			retry(it)
			continue
		}
		if !counts {
			continue
		}
		if !r.m.claim(ctx, r.conn.ID, it.externalID) {
			continue
		}
		if _, err := r.m.deliver(ctx, r.conn, r.inbound(repo, it, to)); err != nil {
			r.m.log.Printf("connector %s: deliver %s: %s", r.conn.ID, it.externalID, errkind.Of(err))
			r.m.unclaim(r.conn.ID, it.externalID)
			retry(it)
		}
	}
	// A full page means GitHub has more after its last item: stop the cursor there (results are
	// ascending by updated time) so the next poll continues instead of skipping the rest.
	if len(issues) == githubPageSize && issues[len(issues)-1].UpdatedAt.Before(next) {
		next = issues[len(issues)-1].UpdatedAt
	}
	if len(comments) == githubPageSize && comments[len(comments)-1].UpdatedAt.Before(next) {
		next = comments[len(comments)-1].UpdatedAt
	}
	if failedAt != nil && failedAt.Before(next) {
		next = *failedAt
	}
	if next.After(since) {
		r.state.Repos[repo] = next
		r.saveState(ctx)
	}
	return nil
}

func earliest(a, b *time.Time) *time.Time {
	if a == nil || b.Before(*a) {
		return b
	}
	return a
}

// triggers reports whether an item is a mention: the trigger word, and no ton618 marker (bot
// replies never trigger). route then decides whether its author counts.
func (r *githubRunner) triggers(it githubItem) bool {
	return !HasGitHubMarker(it.body) && containsTrigger(it.body, r.trigger)
}

func (r *githubRunner) inbound(repo string, it githubItem, to mentionRoute) inbound {
	kind := "issue"
	if it.issue.isPR() {
		kind = "pull request"
	}
	where := fmt.Sprintf("%s#%d", repo, it.issue.Number)
	var sb strings.Builder
	if it.isComment {
		fmt.Fprintf(&sb, "Comment on %s %s %q (%s):\n", kind, where, it.issue.Title, it.issue.HTMLURL)
	} else {
		fmt.Fprintf(&sb, "New %s %s (%s):\n", kind, where, it.issue.HTMLURL)
	}
	sb.WriteString(strings.TrimSpace(it.body))
	if it.isComment && it.url != "" {
		sb.WriteString("\n\n(comment: " + it.url + ")")
	}
	if to.threadID != "" { // only captains are told how a connection works
		sb.WriteString("\n\nThis is your pull request. Answer there with `ton connectors reply <conversationId> \"...\"`.")
	}
	return inbound{
		externalID:  it.externalID,
		externalKey: fmt.Sprintf("github:%s#%d", repo, it.issue.Number),
		sender:      it.author,
		userID:      to.userID,
		threadID:    to.threadID,
		where:       where,
		text:        sb.String(),
		meta: protocol.ExternalConversationMeta{
			Title:         it.issue.Title,
			URL:           it.issue.HTMLURL,
			Repo:          repo,
			Number:        it.issue.Number,
			IsPullRequest: it.issue.isPR(),
		},
	}
}

func (r *githubRunner) getJSON(ctx context.Context, endpoint string, dst any) error {
	out, err := r.gh.Run(ctx, []string{"api", "-H", "Accept: application/vnd.github+json", endpoint}, nil)
	if err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(out), dst); err != nil {
		return fmt.Errorf("parse %s: %w", strings.SplitN(endpoint, "?", 2)[0], err)
	}
	return nil
}

// --- Reply & test ---

// githubOutlet posts replies as comments. GitHub has no key against doubles, so a comment is only posted
// again when the agent asks for it.
func (m *Manager) githubOutlet(c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput) (outlet, error) {
	repo, num := conv.Meta.Repo, conv.Meta.Number
	if repo == "" || num <= 0 {
		return outlet{}, errors.New("conversation has no GitHub issue to reply to")
	}
	if _, ok := NormalizeGitHubRepo(repo); !ok {
		return outlet{}, fmt.Errorf("invalid repository %q", repo)
	}
	gh, err := m.gh()
	if err != nil {
		return outlet{}, err
	}
	return outlet{
		tries: 1,
		seen:  func(id string) string { return "gh:comment:" + id },
		plan: func(context.Context) ([]string, error) {
			if len(in.Files) > 0 {
				return nil, errors.New("GitHub replies can't carry files; link to them in the text")
			}
			chunks := splitText(in.Text, githubCommentLimit)
			for i, chunk := range chunks {
				chunks[i] = chunk + "\n\n" + GitHubMarker(c.BotID)
			}
			return chunks, nil
		},
		post: func(ctx context.Context, comment, _ string) (id, url string, err error) {
			body, _ := json.Marshal(map[string]string{"body": comment})
			out, err := gh.Run(ctx, []string{"api", "-X", "POST", fmt.Sprintf("repos/%s/issues/%d/comments", repo, num), "--input", "-"}, body)
			if err != nil {
				return "", "", err
			}
			var created struct {
				ID      int64  `json:"id"`
				HTMLURL string `json:"html_url"`
			}
			_ = json.Unmarshal([]byte(out), &created)
			if created.ID != 0 {
				id = strconv.FormatInt(created.ID, 10)
			}
			return id, created.HTMLURL, nil
		},
	}, nil
}

func (m *Manager) testGitHub(ctx context.Context, c protocol.Connector) protocol.ConnectorTestResult {
	gh, err := m.gh()
	if err != nil {
		return protocol.ConnectorTestResult{Message: err.Error()}
	}
	login, err := ghLogin(ctx, gh)
	if err != nil {
		return protocol.ConnectorTestResult{Message: "gh is not signed in: " + err.Error()}
	}
	if c.GitHub == nil || len(normalizeList(c.GitHub.Repos)) == 0 {
		return protocol.ConnectorTestResult{Message: fmt.Sprintf("Signed in as %s, but no repositories are configured.", login)}
	}
	var ok, bad []string
	for _, raw := range normalizeList(c.GitHub.Repos) {
		repo, valid := NormalizeGitHubRepo(raw)
		if !valid {
			bad = append(bad, fmt.Sprintf("%s (not owner/repo)", raw))
			continue
		}
		if _, err := gh.Run(ctx, []string{"api", "repos/" + repo, "--jq", ".full_name"}, nil); err != nil {
			bad = append(bad, fmt.Sprintf("%s (%v)", repo, err))
			continue
		}
		ok = append(ok, repo)
	}
	if len(bad) > 0 {
		return protocol.ConnectorTestResult{Message: fmt.Sprintf("Signed in as %s. Cannot read: %s.", login, strings.Join(bad, "; "))}
	}
	return protocol.ConnectorTestResult{OK: true, Message: fmt.Sprintf("Signed in as %s; can read %s.", login, strings.Join(ok, ", "))}
}
