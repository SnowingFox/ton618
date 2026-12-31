package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The server reads the open pull requests of its threads and issues itself (TON-472), so that no agent has
// to ask GitHub in a loop. The scheduler leader is the only reader of a database.

const (
	pullReadTick     = 15 * time.Second
	pullReadBusy     = time.Minute      // checks run, or the thread works
	pullReadQuiet    = 10 * time.Minute // everything else that is open
	pullReadLongest  = time.Hour        // after many reads without an answer
	pullReadTimeout  = 20 * time.Second
	pullReadsPerTick = 200
)

// RunPullRequestReader reads pull requests until ctx ends (start it under watchCtx, so that a draining
// server stops on handover).
func (s *Server) RunPullRequestReader(ctx context.Context) {
	if s.db == nil || s.coordinator == nil || !turn.PullRequestUpdatesOn() {
		return
	}
	t := time.NewTicker(pullReadTick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.automations != nil && s.automations.IsLeader() {
				runGuarded("pull requests", func() {
					s.readPullRequests(ctx, time.Now())
					s.tellPullRequests(ctx, time.Now())
				})
			}
		}
	}
}

// pullBatch is one request: pull requests of one repository, read as one person.
type pullBatch struct {
	workspaceID, personID, repo string
	targetID                    string // where the threads work, for the gh of that computer
	prs                         []db.PullRequestRow
}

func (s *Server) readPullRequests(ctx context.Context, now time.Time) {
	if err := s.db.TrackLinkedPullRequests(ctx); err != nil {
		log.Printf("pull requests: %s", errkind.Of(err))
	}
	due, err := s.db.DuePullRequests(ctx, now, pullReadsPerTick)
	if err != nil {
		log.Printf("pull requests: %s", errkind.Of(err))
		return
	}
	limited := map[string]bool{} // people GitHub limits now
	for _, b := range s.pullBatches(ctx, due) {
		if ctx.Err() != nil {
			return
		}
		var seen map[int]githubapp.WatchedPull
		err := errNoRepoAccess
		if b.personID != "" && !limited[b.personID] {
			seen, err = s.askPullRequests(ctx, b)
			limited[b.personID] = githubapp.IsLimited(err)
		}
		s.savePullRequests(ctx, b, seen, err, now)
	}
}

// pullBatches groups what is due. A pull request is read as the person its thread works for, and as nobody
// else: without a thread there is nobody to read it as.
func (s *Server) pullBatches(ctx context.Context, due []db.PullRequestRow) []*pullBatch {
	owners := map[string]*protocol.Thread{}
	people := map[string]string{}
	open := map[string]*pullBatch{}
	var out []*pullBatch
	for _, pr := range due {
		th, known := owners[pr.OwnerID]
		if !known && pr.OwnerID != "" {
			if got, err := s.db.GetThread(ctx, pr.OwnerID); err == nil {
				th = &got
				people[pr.OwnerID] = s.threadGitPerson(ctx, got)
			}
			owners[pr.OwnerID] = th
		}
		person, targetID := "", ""
		if th != nil && s.followsPullRequest(ctx, *th, pr) {
			person, targetID = people[pr.OwnerID], th.TargetID
		}
		key := strings.Join([]string{pr.WorkspaceID, person, targetID, pr.Repo}, "\x00")
		b := open[key]
		if b == nil || len(b.prs) == githubapp.MaxWatchedPulls {
			b = &pullBatch{workspaceID: pr.WorkspaceID, personID: person, repo: pr.Repo, targetID: targetID}
			open[key] = b
			out = append(out, b)
		}
		b.prs = append(b.prs, pr)
	}
	return out
}

// followsPullRequest: the thread opened it, or an issue of the thread links to it and it is in the repository
// of the thread's project. Whoever may edit the issue can link anything: a link must not make the thread's
// person read another repository for them.
func (s *Server) followsPullRequest(ctx context.Context, th protocol.Thread, pr db.PullRequestRow) bool {
	if th.WorkspaceID != pr.WorkspaceID || th.IsCaptain || th.Archived {
		return false
	}
	if pr.Opened {
		return true
	}
	if th.ProjectID == "" {
		return false
	}
	proj, err := s.db.GetProject(ctx, th.ProjectID)
	return err == nil && strings.EqualFold(s.projectRepoSlug(proj), pr.Repo)
}

// askPullRequests asks GitHub as the person: with the account they connected, else with the gh login of the
// computer the thread runs on, when that computer is their own (as the lists do, fetchRepoPRs).
func (s *Server) askPullRequests(ctx context.Context, b *pullBatch) (map[int]githubapp.WatchedPull, error) {
	ctx, cancel := context.WithTimeout(ctx, pullReadTimeout)
	defer cancel()
	numbers := make([]int, len(b.prs))
	for i, pr := range b.prs {
		numbers[i] = pr.Number
	}
	who, err := s.repoReader(ctx, b.workspaceID, b.personID, b.repo)
	if err == nil && who.Account().ID != 0 && !who.OnlyPublic() { // GraphQL answers nobody without an account
		return who.WatchedPulls(ctx, numbers)
	}
	if err != nil && !errors.Is(err, errNoRepoAccess) {
		return nil, err
	}
	if !s.hasGitHub() || !s.mayUseGitLogin(ctx, b.targetID, b.personID) {
		return nil, errNoRepoAccess
	}
	_, tgt, err := s.execTargetFor(ctx, b.targetID)
	if err != nil {
		return nil, err
	}
	return ghWatchedPulls(ctx, tgt, b.repo, numbers)
}

func ghWatchedPulls(ctx context.Context, tgt target.ExecutionTarget, repo string, numbers []int) (map[int]githubapp.WatchedPull, error) {
	body, err := githubapp.WatchedPullsRequest(repo, numbers)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "gh", Args: []string{"api", "graphql", "--hostname", "github.com", "--input", "-"},
		Stdin: raw, Timeout: pullReadTimeout, Env: map[string]string{"GH_PROMPT_DISABLED": "1", "GH_NO_UPDATE_NOTIFIER": "1", "NO_COLOR": "1"}})
	if err != nil {
		return nil, err
	}
	// gh exits 1 when one of several pull requests is missing, and still prints the others.
	seen, err := githubapp.ParseWatchedPulls([]byte(res.Stdout))
	if err != nil && res.ExitCode != 0 && !githubapp.IsLimited(err) {
		return nil, errNoRepoAccess
	}
	return seen, err
}

func (s *Server) savePullRequests(ctx context.Context, b *pullBatch, seen map[int]githubapp.WatchedPull, err error, now time.Time) {
	if err != nil && !errors.Is(err, errNoRepoAccess) {
		log.Printf("pull requests: read %d as %s: %s", len(b.prs), b.personID, errkind.Of(err))
	}
	for _, pr := range b.prs {
		w, ok := seen[pr.Number]
		if !ok {
			if err := s.db.PutOffPullRequests(ctx, []string{pr.ID}, now.Add(pullReadBackoff(pr.Failures))); err != nil {
				log.Printf("pull requests: %s", errkind.Of(err))
			}
			continue
		}
		next := seenPullRequest(w)
		facts, at := pullFacts(pr, next, w.Remarks), nextPullRead(next, pr.OwnerActive, now)
		if pr.CreatedAt.Sub(w.CreatedAt) > time.Hour {
			markKnown(pr, next, facts)
		}
		next.Mergeable = knownMergeable(pr, next)
		if err := s.db.SavePullRequestSeen(ctx, pr.ID, next, pr.OwnerID, b.personID, facts, now, at); err != nil {
			log.Printf("pull requests: %s", errkind.Of(err))
		}
	}
}

// markKnown marks what the thread of an old pull request knows already when it comes under watch: how it stood at
// the first look. GitHub often works out only then whether it conflicts, and says so a few looks later.
func markKnown(pr db.PullRequestRow, seen db.PullRequestSeen, facts []db.PullFact) {
	first := pr.ReadAt == nil
	late := !first && pr.Seen.Mergeable == "unknown" && pr.Seen.HeadSHA == seen.HeadSHA
	for i := range facts {
		facts[i].Known = first || late && facts[i].Key == conflictKey(seen)
	}
}

// knownMergeable is what to store. "unknown" stays only while GitHub hasn't said it once since the first look: later
// the answer before it stays, and after a push there is none yet ("").
func knownMergeable(pr db.PullRequestRow, seen db.PullRequestSeen) string {
	switch {
	case seen.Mergeable != "unknown" || pr.ReadAt == nil:
		return seen.Mergeable
	case pr.Seen.HeadSHA == seen.HeadSHA:
		return pr.Seen.Mergeable
	}
	return ""
}

// nextPullRead is when to look again, nil for never: a merged or closed pull request is finished.
func nextPullRead(seen db.PullRequestSeen, ownerActive bool, now time.Time) *time.Time {
	if seen.State != "open" {
		return nil
	}
	at := now.Add(pullReadQuiet)
	if ownerActive || seen.ChecksState == "pending" || seen.Mergeable == "unknown" { // unknown: GitHub still works it out
		at = now.Add(pullReadBusy)
	}
	return &at
}

// pullReadBackoff doubles from one minute to an hour.
func pullReadBackoff(failures int) time.Duration {
	return min(pullReadBusy<<min(failures, 10), pullReadLongest)
}

const (
	pullTitleMax = 200
	checkNameMax = 120
	checksKept   = 20
)

// seenPullRequest cuts GitHub's texts to a sane length before they are stored.
func seenPullRequest(w githubapp.WatchedPull) db.PullRequestSeen {
	out := db.PullRequestSeen{State: w.State, IsDraft: w.IsDraft, Title: truncatePreview(plainText(w.Title), pullTitleMax), HeadRef: w.HeadRef,
		HeadSHA: w.HeadSHA, BaseRef: w.BaseRef, Mergeable: w.Mergeable, ChecksState: w.ChecksState, ReviewDecision: w.ReviewDecision}
	for _, c := range w.FailedChecks[:min(len(w.FailedChecks), checksKept)] {
		url := c.URL
		if !strings.HasPrefix(url, "https://") || len(url) > 500 || plainText(url) != url {
			url = ""
		}
		out.FailedChecks = append(out.FailedChecks, db.FailedCheck{Name: truncatePreview(plainText(c.Name), checkNameMax), URL: url})
	}
	return out
}
