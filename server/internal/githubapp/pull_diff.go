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

const (
	pullFilePage = 100
	// maxPullFiles is what GitHub lists of one pull request.
	maxPullFiles = 3000
	// pullPagesAtOnce is how many pages of files are asked for at the same time.
	pullPagesAtOnce = 5
	// maxCheckPages bounds the checks of one commit: 500 runs, and as many statuses.
	maxCheckPages = 5
)

// PullFile is one file that a pull request changes, as GitHub lists it. It gives no Patch for a binary file, for one that only
// got a new name, and for a very large change.
type PullFile struct {
	Path      string `json:"filename"`
	OldPath   string `json:"previous_filename"`
	Status    string `json:"status"` // added | removed | modified | renamed | copied | changed
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Patch     string `json:"patch"`
	// ContentsURL ends with the commit that the list was made for.
	ContentsURL string `json:"contents_url"`
}

// CheckResult is a check run, or a commit status in the same words.
type CheckResult struct {
	Name, Status, Conclusion, URL string
}

// Pull is one pull request of the person's repository, and how many files it changes.
func (x *Person) Pull(ctx context.Context, number int) (PullRequest, int, error) {
	base, err := repoPath(x.repo)
	if err != nil {
		return PullRequest{}, 0, err
	}
	var g struct {
		ghPull
		ChangedFiles int `json:"changed_files"`
	}
	if err := x.send(ctx, http.MethodGet, fmt.Sprintf("%s/pulls/%d", base, number), nil, &g); err != nil {
		return PullRequest{}, 0, err
	}
	return g.toPull(), g.ChangedFiles, nil
}

// PullFiles lists what a pull request changes. count is how many files that are; GitHub lists the first 3000.
func (x *Person) PullFiles(ctx context.Context, number, count int) ([]PullFile, error) {
	base, err := repoPath(x.repo)
	if err != nil {
		return nil, err
	}
	pages := make([][]PullFile, max(1, (min(count, maxPullFiles)+pullFilePage-1)/pullFilePage))
	errs := make([]error, len(pages))
	places := make(chan struct{}, pullPagesAtOnce)
	var wg sync.WaitGroup
	for i := range pages {
		places <- struct{}{}
		wg.Go(func() {
			defer func() { <-places }()
			pages[i], errs[i] = x.pullFilePage(ctx, fmt.Sprintf("%s/pulls/%d/files", base, number), i+1, pullFilePage)
		})
	}
	wg.Wait()
	var out []PullFile
	for _, p := range pages {
		out = append(out, p...)
	}
	return out, errors.Join(errs...)
}

// pullFilePage is one page of size files. When their patches are too large for one answer it asks again for a tenth at a time.
func (x *Person) pullFilePage(ctx context.Context, path string, page, size int) (out []PullFile, err error) {
	err = x.send(ctx, http.MethodGet, fmt.Sprintf("%s?per_page=%d&page=%d", path, size, page), nil, &out)
	if size < 10 || !errors.Is(err, ErrAnswerTooLarge) {
		return out, err
	}
	out = nil
	for i := range 10 {
		part, err := x.pullFilePage(ctx, path, (page-1)*10+i+1, size/10)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

// errMoreChecks: the commit has more checks than were read.
var errMoreChecks = errors.New("github: more checks than are read")

// CommitChecks is every check of a commit: the check runs and the older commit statuses. With an error it is what GitHub told,
// and something is missing.
func (x *Person) CommitChecks(ctx context.Context, sha string) ([]CheckResult, error) {
	base, err := repoPath(x.repo)
	if err != nil {
		return nil, err
	}
	if sha == "" {
		return nil, errors.New("github: no commit to read the checks of")
	}
	commit := base + "/commits/" + url.PathEscape(sha)
	var runs, statuses []CheckResult
	var runsErr, statusesErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		runsErr = everyPage(func(page int) (int, int, error) {
			var a struct {
				Total int `json:"total_count"`
				Runs  []struct {
					Name       string `json:"name"`
					Status     string `json:"status"`
					Conclusion string `json:"conclusion"`
					URL        string `json:"html_url"`
					DetailsURL string `json:"details_url"`
				} `json:"check_runs"`
			}
			err := x.send(ctx, http.MethodGet, fmt.Sprintf("%s/check-runs?per_page=100&page=%d", commit, page), nil, &a)
			for _, r := range a.Runs {
				link := r.URL
				if link == "" {
					link = r.DetailsURL
				}
				runs = append(runs, CheckResult{Name: r.Name, Status: strings.ToLower(r.Status), Conclusion: strings.ToLower(r.Conclusion), URL: link})
			}
			return len(a.Runs), a.Total, err
		})
	})
	wg.Go(func() {
		statusesErr = everyPage(func(page int) (int, int, error) {
			var a struct {
				Total    int `json:"total_count"`
				Statuses []struct {
					Context string `json:"context"`
					State   string `json:"state"`
					URL     string `json:"target_url"`
				} `json:"statuses"`
			}
			err := x.send(ctx, http.MethodGet, fmt.Sprintf("%s/status?per_page=100&page=%d", commit, page), nil, &a)
			for _, s := range a.Statuses {
				c := CheckResult{Name: s.Context, Status: "completed", Conclusion: strings.ToLower(s.State), URL: s.URL}
				switch c.Conclusion {
				case "pending": // all that a status can say until it has ended
					c.Status, c.Conclusion = "in_progress", ""
				case "error":
					c.Conclusion = "failure"
				}
				statuses = append(statuses, c)
			}
			return len(a.Statuses), a.Total, err
		})
	})
	wg.Wait()
	return append(runs, statuses...), errors.Join(runsErr, statusesErr)
}

// everyPage asks for page after page until all of total are there.
func everyPage(ask func(page int) (got, total int, err error)) error {
	seen := 0
	for page := 1; page <= maxCheckPages; page++ {
		got, total, err := ask(page)
		if err != nil {
			return err
		}
		if seen += got; seen >= total {
			return nil
		}
		if got == 0 {
			break
		}
	}
	return errMoreChecks
}
