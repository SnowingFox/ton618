package githost

import (
	"context"
	"net/http"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

var _ DiffProvider = (*GitHubProvider)(nil)

func (g *GitHubProvider) ReadChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int) (out ChangeRequestDiff, err error) {
	who, err := g.reader(ctx, ref, auth)
	if err != nil {
		return out, err
	}
	pr, count, err := who.Pull(ctx, number)
	if githubapp.IsStatus(err, http.StatusNotFound) {
		return out, ErrNoSuchChangeRequest
	}
	if err != nil {
		return out, err
	}
	var (
		wg     sync.WaitGroup
		checks []githubapp.CheckResult
		chkErr error
	)
	wg.Go(func() { checks, chkErr = who.CommitChecks(ctx, pr.HeadSHA) })
	files, err := who.PullFiles(ctx, number, count)
	wg.Wait()
	if err != nil {
		return out, err
	}
	for _, c := range checks {
		out.Checks = append(out.Checks, Check{Name: c.Name, Result: gitHubCheckResult(c), URL: c.URL})
	}
	for _, f := range files {
		out.Files = append(out.Files, gitHubChangedFile(f))
	}
	out.ChangeRequest, out.FileCount = ghPullToChangeRequest(ref, pr), max(count, len(files))
	out.ChecksUnknown, out.ChecksState = chkErr != nil, ChecksState(out.Checks)
	if out.ChecksUnknown && out.ChecksState != "failing" {
		out.ChecksState = "" // what is missing may have failed
	}
	return out, nil
}

func gitHubChangedFile(f githubapp.PullFile) ChangedFile {
	out := ChangedFile{Path: f.Path, OldPath: f.OldPath, Status: f.Status, Additions: f.Additions, Deletions: f.Deletions, Patch: f.Patch}
	switch f.Status {
	case "removed":
		out.Status = "deleted"
	case "changed": // another type or mode
		out.Status = "modified"
	}
	if f.Patch == "" {
		if out.NoPatch = NoPatchNoText; f.Additions+f.Deletions > 0 {
			out.NoPatch = NoPatchTooLarge
		}
	}
	return out
}

// gitHubCheckResult: a check that hasn't completed has no result yet, whatever else GitHub says about it.
func gitHubCheckResult(c githubapp.CheckResult) string {
	switch c.Status {
	case "completed":
	case "in_progress":
		return "running"
	default: // queued, waiting, pending, requested
		return "queued"
	}
	switch c.Conclusion {
	case "success":
		return "passed"
	case "failure", "timed_out", "startup_failure", "action_required":
		return "failed"
	case "cancelled", "skipped", "neutral":
		return c.Conclusion
	}
	return "unknown"
}
