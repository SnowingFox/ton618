package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// GitHubMentions decides whose mention counts and which thread takes it (TON-371). The API server
// implements it, because the answers follow its access rules.
type GitHubMentions interface {
	// MentionAuthor is the ton618 user a GitHub account belongs to: connected now, and a member of
	// the workspace now. "" means the comment is ignored.
	MentionAuthor(ctx context.Context, workspaceID string, githubID int64) (string, error)
	// MayMessage reports whether a user may send messages to a thread. listed: the connection
	// names them in its allowed logins.
	MayMessage(ctx context.Context, threadID, userID string, listed bool) (bool, error)
	// PullRequestThread is the thread that works on a branch of repo and that userID may message
	// ("" when there is none).
	PullRequestThread(ctx context.Context, workspaceID, repo, branch, userID string) (string, error)
}

// SetGitHubMentions wires the author and routing rules. Without them no GitHub mention counts.
func (m *Manager) SetGitHubMentions(g GitHubMentions) { m.mentions.Store(&g) }

// mentionRoute is where a mention goes: who wrote it and, for a pull request, the thread that owns
// its branch ("" = the captain).
type mentionRoute struct {
	userID   string
	threadID string
}

// route decides whether a mention counts and where it goes. A mention that doesn't count leaves
// its reason on the connection, where the captain's owner sees it.
func (r *githubRunner) route(ctx context.Context, repo string, it githubItem) (mentionRoute, bool, error) {
	ignore := func(why string) (mentionRoute, bool, error) {
		r.ignored = fmt.Sprintf(" Ignored @%s on %s#%d: %s.", it.author, repo, it.issue.Number, why)
		return mentionRoute{}, false, nil
	}
	listed := r.allowed[strings.ToLower(it.author)]
	if len(r.allowed) > 0 && !listed {
		return ignore("not one of the allowed logins")
	}
	rules := r.m.mentions.Load()
	if rules == nil {
		return mentionRoute{}, false, errors.New("GitHub mentions aren't set up on this server")
	}
	ws := r.conn.WorkspaceID
	person, err := (*rules).MentionAuthor(ctx, ws, it.authorID)
	if err != nil {
		return mentionRoute{}, false, err
	}
	if person == "" {
		return ignore("no member of this workspace has connected that GitHub account")
	}
	out := mentionRoute{userID: person}
	if it.issue.isPR() {
		branch, err := r.pullBranch(ctx, repo, it.issue.Number)
		if err != nil {
			return mentionRoute{}, false, err
		}
		if branch != "" {
			if out.threadID, err = (*rules).PullRequestThread(ctx, ws, repo, branch, person); err != nil || out.threadID != "" {
				return out, err == nil, err
			}
		}
	}
	ok, err := (*rules).MayMessage(ctx, r.conn.BotID, person, listed)
	if err != nil {
		return mentionRoute{}, false, err
	}
	if !ok {
		return ignore("they can't message this captain")
	}
	return out, true, nil
}

// pullBranch is the branch of repo a pull request comes from ("" when it comes from a fork: a
// branch there says nothing about a thread's branch with the same name).
func (r *githubRunner) pullBranch(ctx context.Context, repo string, number int) (string, error) {
	var pull struct {
		Head struct {
			Ref  string `json:"ref"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"head"`
	}
	if err := r.getJSON(ctx, fmt.Sprintf("repos/%s/pulls/%d", repo, number), &pull); err != nil {
		return "", err
	}
	if !strings.EqualFold(pull.Head.Repo.FullName, repo) {
		return "", nil
	}
	return pull.Head.Ref, nil
}
