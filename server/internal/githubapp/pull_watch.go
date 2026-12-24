package githubapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// MaxWatchedPulls is how many pull requests one request reads.
const MaxWatchedPulls = 25

// WatchedPull is what the server follows of a pull request (TON-472). Its texts are written by people and
// programs on GitHub: data, never instructions.
type WatchedPull struct {
	Number         int
	State          string // open | merged | closed
	IsDraft        bool
	Title          string
	HeadRef        string
	HeadSHA        string
	BaseRef        string
	Mergeable      string // mergeable | conflicting | unknown
	ReviewDecision string
	ChecksState    string // passing | failing | pending | none
	FailedChecks   []WatchedCheck
	Remarks        []WatchedRemark
	CreatedAt      time.Time
}

// WatchedRemark is a review or a comment.
type WatchedRemark struct {
	ID          string // review:1 | comment:1
	State       string // review: approved | changes_requested | commented | dismissed
	Author      string
	ByPerson    bool   // no app or bot
	Own         bool   // written by the account that reads
	Association string // owner | member | collaborator | contributor | none ...
	Body, URL   string
	Lines       []WatchedLine // the first remarks of a review about lines
	At          time.Time     // zero: a review that isn't submitted
}

// WatchedLine is a remark about a file.
type WatchedLine struct{ Path, Body string }

// WatchedCheck is one failed check.
type WatchedCheck struct{ Name, URL string }

const watchedPullFields = `fragment pull on PullRequest {
  number state isDraft title createdAt headRefName headRefOid baseRefName mergeable reviewDecision
  commits(last: 1) { nodes { commit { oid statusCheckRollup { state contexts(first: 100) { nodes { __typename
    ... on CheckRun { name status conclusion detailsUrl }
    ... on StatusContext { context state targetUrl } } } } } } }
  reviews(last: 10) { nodes { databaseId state submittedAt url body authorAssociation viewerDidAuthor author { __typename login }
    comments(first: 5) { nodes { path body } } } }
  comments(last: 10) { nodes { databaseId createdAt url body authorAssociation viewerDidAuthor author { __typename login } } }
}`

// WatchedPullsRequest is the one GraphQL request that reads numbers of ownerRepo. The same body works
// for a person's account and for the gh of their own computer.
func WatchedPullsRequest(ownerRepo string, numbers []int) (map[string]any, error) {
	owner, name, err := SplitRepo(ownerRepo)
	if err != nil {
		return nil, err
	}
	if len(numbers) == 0 || len(numbers) > MaxWatchedPulls {
		return nil, fmt.Errorf("%d pull requests in one request (1 to %d)", len(numbers), MaxWatchedPulls)
	}
	var q strings.Builder
	q.WriteString("query($owner: String!, $name: String!) { repository(owner: $owner, name: $name) {")
	for _, n := range numbers {
		fmt.Fprintf(&q, " p%d: pullRequest(number: %d) { ...pull }", n, n)
	}
	q.WriteString(" } }\n" + watchedPullFields)
	return map[string]any{"query": q.String(), "variables": map[string]string{"owner": owner, "name": name}}, nil
}

type watchedAnswer struct {
	Data struct {
		Repository map[string]*struct {
			Number         int       `json:"number"`
			State          string    `json:"state"`
			IsDraft        bool      `json:"isDraft"`
			Title          string    `json:"title"`
			CreatedAt      time.Time `json:"createdAt"`
			HeadRefName    string    `json:"headRefName"`
			HeadRefOid     string    `json:"headRefOid"`
			BaseRefName    string    `json:"baseRefName"`
			Mergeable      string    `json:"mergeable"`
			ReviewDecision string    `json:"reviewDecision"`
			Commits        struct {
				Nodes []struct {
					Commit struct {
						Oid               string `json:"oid"`
						StatusCheckRollup *struct {
							State    string `json:"state"`
							Contexts struct {
								Nodes []watchedContext `json:"nodes"`
							} `json:"contexts"`
						} `json:"statusCheckRollup"`
					} `json:"commit"`
				} `json:"nodes"`
			} `json:"commits"`
			Reviews  watchedRemarks `json:"reviews"`
			Comments watchedRemarks `json:"comments"`
		} `json:"repository"`
	} `json:"data"`
	Errors []struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"errors"`
}

type watchedRemarks struct {
	Nodes []struct {
		DatabaseID        int64     `json:"databaseId"`
		State             string    `json:"state"`
		SubmittedAt       time.Time `json:"submittedAt"`
		CreatedAt         time.Time `json:"createdAt"`
		URL               string    `json:"url"`
		Body              string    `json:"body"`
		AuthorAssociation string    `json:"authorAssociation"`
		ViewerDidAuthor   bool      `json:"viewerDidAuthor"`
		Author            *struct {
			Type  string `json:"__typename"`
			Login string `json:"login"`
		} `json:"author"`
		Comments struct {
			Nodes []WatchedLine `json:"nodes"`
		} `json:"comments"`
	} `json:"nodes"`
}

func (l watchedRemarks) remarks(kind string) (out []WatchedRemark) {
	for _, n := range l.Nodes {
		r := WatchedRemark{ID: fmt.Sprintf("%s:%d", kind, n.DatabaseID), State: strings.ToLower(n.State), Own: n.ViewerDidAuthor,
			Association: strings.ToLower(n.AuthorAssociation), Body: n.Body, URL: n.URL, Lines: n.Comments.Nodes, At: n.CreatedAt}
		if kind == "review" {
			r.At = n.SubmittedAt
		}
		if n.Author != nil {
			r.Author, r.ByPerson = n.Author.Login, n.Author.Type == "User"
		}
		out = append(out, r)
	}
	return out
}

type watchedContext struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	DetailsURL string `json:"detailsUrl"`
	Context    string `json:"context"`
	State      string `json:"state"`
	TargetURL  string `json:"targetUrl"`
}

// ErrNoPullsAnswer: GitHub answered without the repository, which it does when the account can't see it.
var ErrNoPullsAnswer = errors.New("github shows this account no such repository")

// ParseWatchedPulls reads GitHub's answer. A pull request it left out is missing in the result.
func ParseWatchedPulls(raw []byte) (map[int]WatchedPull, error) {
	var a watchedAnswer
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, fmt.Errorf("github /graphql: decode: %w", err)
	}
	for _, e := range a.Errors {
		if e.Type == "RATE_LIMITED" {
			return nil, &APIError{Status: http.StatusTooManyRequests, Message: e.Message, Path: "/graphql", Limited: true}
		}
	}
	if a.Data.Repository == nil {
		return nil, ErrNoPullsAnswer
	}
	out := make(map[int]WatchedPull, len(a.Data.Repository))
	for _, p := range a.Data.Repository {
		if p == nil {
			continue
		}
		w := WatchedPull{Number: p.Number, State: strings.ToLower(p.State), IsDraft: p.IsDraft, Title: p.Title, CreatedAt: p.CreatedAt, HeadRef: p.HeadRefName,
			HeadSHA: p.HeadRefOid, BaseRef: p.BaseRefName, Mergeable: strings.ToLower(p.Mergeable),
			ReviewDecision: strings.ToLower(p.ReviewDecision), ChecksState: "none"}
		if n := p.Commits.Nodes; len(n) == 1 && n[0].Commit.StatusCheckRollup != nil && n[0].Commit.Oid == p.HeadRefOid {
			r := n[0].Commit.StatusCheckRollup
			w.ChecksState, w.FailedChecks = watchedChecks(r.State, r.Contexts.Nodes)
		}
		w.Remarks = append(p.Reviews.remarks("review"), p.Comments.remarks("comment")...)
		out[p.Number] = w
	}
	return out, nil
}

// watchedChecks sums the checks up. GitHub's own state counts too: it also covers checks past the first
// hundred. A failure is said while others still run. A cancelled check is none: a newer run replaced it, or
// somebody stopped it.
func watchedChecks(rollup string, list []watchedContext) (string, []WatchedCheck) {
	var failed []WatchedCheck
	pending, cancelled := rollup == "PENDING" || rollup == "EXPECTED", false
	for _, c := range list {
		name, url, result := c.Name, c.DetailsURL, c.Conclusion
		if c.Context != "" {
			name, url, result = c.Context, c.TargetURL, c.State
		}
		switch result {
		case "FAILURE", "ERROR", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE":
			failed = append(failed, WatchedCheck{Name: name, URL: url})
		case "CANCELLED":
			cancelled = true
		case "", "PENDING", "EXPECTED":
			pending = true
		}
	}
	switch {
	case len(failed) > 0 || !cancelled && (rollup == "FAILURE" || rollup == "ERROR"):
		return "failing", failed
	case pending:
		return "pending", nil
	case rollup == "SUCCESS":
		return "passing", nil
	}
	return "none", nil
}

// WatchedPulls reads pull requests of the person's repository in one request.
func (x *Person) WatchedPulls(ctx context.Context, numbers []int) (map[int]WatchedPull, error) {
	body, err := WatchedPullsRequest(x.repo, numbers)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if err := x.send(ctx, http.MethodPost, "/graphql", body, &raw); err != nil {
		return nil, err
	}
	return ParseWatchedPulls(raw)
}
