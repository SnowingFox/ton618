package githubapp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Whoever reviews a pull request asks for it several times: once for the list, then file by file. What it changes stays the same
// as long as its newest commit does, so that is kept for a few minutes, for the one person it was read for (TON-632). Whether
// they still may read it is asked every time, and which commit is the newest too.

const (
	keepFiles = 5 * time.Minute
	// keepChecks is short: a check that has ended can be started again on the same commit.
	keepChecks   = time.Minute
	maxKept      = 64
	maxKeptBytes = 32 << 20 // of patches, all together
)

type keptPulls struct {
	mu    sync.Mutex
	items map[string]keptPull
}

type keptPull struct {
	files  []PullFile
	checks []CheckResult
	bytes  int
	until  time.Time
}

func (k *keptPulls) get(key string, now time.Time) (keptPull, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	v, ok := k.items[key]
	return v, ok && now.Before(v.until)
}

func (k *keptPulls) put(key string, v keptPull, now time.Time) {
	if v.bytes > maxKeptBytes/4 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.items == nil {
		k.items = map[string]keptPull{}
	}
	k.items[key] = v
	for {
		total, first := 0, ""
		for at, item := range k.items {
			if !now.Before(item.until) {
				delete(k.items, at)
				continue
			}
			total += item.bytes
			if first == "" || item.until.Before(k.items[first].until) {
				first = at
			}
		}
		if len(k.items) <= maxKept && total <= maxKeptBytes {
			return
		}
		delete(k.items, first)
	}
}

// keptKey is "" when nothing may be kept: it isn't known for whom, or for which commit.
func (x *Person) keptKey(what string, pr PullRequest) string {
	if x.userID == "" || pr.HeadSHA == "" {
		return ""
	}
	return strings.Join([]string{what, x.workspaceID, x.userID, fmt.Sprint(x.account.ID), strings.ToLower(x.repo), fmt.Sprint(pr.Number), pr.HeadSHA, pr.BaseRef}, "\x00")
}

// FilesOf is PullFiles of pr as Pull just told it. The caller must not change them.
func (x *Person) FilesOf(ctx context.Context, pr PullRequest, count int) ([]PullFile, error) {
	key, now := x.keptKey("files", pr), x.p.now()
	if v, ok := x.p.kept.get(key, now); ok {
		return v.files, nil
	}
	files, err := x.PullFiles(ctx, pr.Number, count)
	if err == nil && key != "" && listedAt(files, pr.HeadSHA) {
		v := keptPull{files: files, until: now.Add(keepFiles)}
		for _, f := range files {
			v.bytes += len(f.Patch) + len(f.Path) + 100
		}
		x.p.kept.put(key, v, now)
	}
	return files, err
}

// listedAt reports whether GitHub made the list for this commit. Right after a push it could still be the one before.
func listedAt(files []PullFile, sha string) bool {
	seen := false
	for _, f := range files {
		if f.Status == "removed" { // names an older commit
			continue
		}
		if !strings.HasSuffix(f.ContentsURL, "ref="+sha) {
			return false
		}
		seen = true
	}
	return seen
}

// ChecksOf is CommitChecks of pr. They are kept only when all of them have ended: one that runs is asked about every time, and
// none at all can mean that they start in a moment.
func (x *Person) ChecksOf(ctx context.Context, pr PullRequest) ([]CheckResult, error) {
	key, now := x.keptKey("checks", pr), x.p.now()
	if v, ok := x.p.kept.get(key, now); ok {
		return v.checks, nil
	}
	checks, err := x.CommitChecks(ctx, pr.HeadSHA)
	ended := err == nil && len(checks) > 0 && key != ""
	for _, c := range checks {
		ended = ended && c.Status == "completed"
	}
	if ended {
		x.p.kept.put(key, keptPull{checks: checks, bytes: 200 * len(checks), until: now.Add(keepChecks)}, now)
	}
	return checks, err
}
