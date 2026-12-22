package api

import (
	"context"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// gitHubMentions implements connectors.GitHubMentions with the server's access rules (TON-371).
type gitHubMentions struct{ s *Server }

// MentionAuthor is the member whose own connected GitHub account wrote a mention. The numeric id
// decides: a login can be renamed and taken by someone else.
func (g gitHubMentions) MentionAuthor(ctx context.Context, workspaceID string, githubID int64) (string, error) {
	s := g.s
	if s.db == nil || s.github == nil || githubID <= 0 {
		return "", nil
	}
	ids, err := s.db.UserIDsWithGitHubAccount(ctx, githubID)
	if err != nil {
		return "", err
	}
	workspaceID = firstNonEmpty(workspaceID, db.DefaultWorkspaceID)
	person := ""
	for _, id := range ids {
		if _, member := s.runAsPrincipal(ctx, workspaceID, id); !member {
			continue
		}
		conn, err := s.github.UserConnectionStatus(ctx, workspaceID, id)
		if err != nil {
			return "", err
		}
		if conn == nil || conn.Stale {
			continue
		}
		if person != "" {
			return "", nil // two members share the account: whose mention it is can't be told
		}
		person = id
	}
	return person, nil
}

// MayMessage applies the rules of the send box: who may write to the thread, and whose computer it
// runs on. listed: the connection's owner named this person, which stands in for the first rule.
func (g gitHubMentions) MayMessage(ctx context.Context, threadID, userID string, listed bool) (bool, error) {
	th, err := g.s.db.GetThread(ctx, threadID)
	if err != nil {
		return false, err
	}
	return g.mayMessage(ctx, th, userID, listed), nil
}

func (g gitHubMentions) mayMessage(ctx context.Context, th protocol.Thread, userID string, listed bool) bool {
	p, member := g.s.runAsPrincipal(ctx, th.WorkspaceID, userID)
	return member && (listed || g.s.canWriteThread(ctx, p, th)) && g.s.threadDeviceUsableBy(ctx, p, th)
}

// PullRequestThread finds the thread a pull request's branch belongs to, the latest one first.
func (g gitHubMentions) PullRequestThread(ctx context.Context, workspaceID, repo, branch, userID string) (string, error) {
	workspaceID = firstNonEmpty(workspaceID, db.DefaultWorkspaceID)
	if isSharedBranchName(branch) {
		return "", nil // many threads share it: it names none of them
	}
	projects, err := g.s.db.ListProjects(ctx, workspaceID, false)
	if err != nil {
		return "", err
	}
	for _, proj := range projects {
		ref, err := githost.ParseURL(proj.RepoURL)
		if err != nil || ref.HostKind != githost.HostGitHub || !strings.EqualFold(ref.RepoPath, repo) || branch == proj.DefaultBranch {
			continue
		}
		threads, err := g.s.db.ListThreadsOnBranch(ctx, workspaceID, proj.ID, "", branch, "", 20)
		if err != nil {
			return "", err
		}
		for _, th := range threads {
			if g.mayMessage(ctx, th, userID, false) {
				return th.ID, nil
			}
		}
	}
	return "", nil
}
