package api

import (
	"fmt"
	"strconv"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestParseGitHubRepoFromURL(t *testing.T) {
	cases := []struct {
		in        string
		wantFull  string
		wantShort string
	}{
		{"https://github.com/SnowingFox/ton618/pull/137", "SnowingFox/ton618", "galaxia"},
		{"git@github.com:SnowingFox/ton618.git", "SnowingFox/ton618", "galaxia"},
		{"https://github.com/example-org/demo.git", "example-org/demo", "demo"},
		{"https://gitlab.example.com/team/repo.git", "", ""},
	}
	for _, tc := range cases {
		full, short := parseGitHubRepoFromURL(tc.in)
		if full != tc.wantFull || short != tc.wantShort {
			t.Fatalf("parseGitHubRepoFromURL(%q) = (%q, %q), want (%q, %q)", tc.in, full, short, tc.wantFull, tc.wantShort)
		}
	}
}

func TestParseGHPRListAndBranchMatching(t *testing.T) {
	raw := `[
		{"number": 20, "title": "Old closed PR", "url": "https://github.com/SnowingFox/ton618/pull/20", "state": "CLOSED", "isDraft": false, "headRefName": "feat/cli", "baseRefName": "main"},
		{"number": 21, "title": "Merged feature", "url": "https://github.com/SnowingFox/ton618/pull/21", "state": "MERGED", "isDraft": false, "headRefName": "demo/stack-01", "baseRefName": "main"},
		{"number": 24, "title": "Draft rewrite", "url": "https://github.com/SnowingFox/ton618/pull/24", "state": "OPEN", "isDraft": true, "headRefName": "feat/machines", "baseRefName": "main"},
		{"number": 25, "title": "Active CLI PR", "url": "https://github.com/SnowingFox/ton618/pull/25", "state": "OPEN", "isDraft": false, "headRefName": "feat/cli", "baseRefName": "main", "additions": 120, "deletions": 14}
	]`
	prs, repo := parseGHPRListJSON([]byte(raw), "")
	if repo != "SnowingFox/ton618" {
		t.Fatalf("expected repo SnowingFox/ton618, got %q", repo)
	}
	if len(prs) != 4 {
		t.Fatalf("expected 4 PRs, got %d", len(prs))
	}
	// Sorted: open (25), draft (24), merged (21), closed (20)
	if prs[0].Number != 25 || prs[0].State != protocol.PullRequestOpen || prs[0].Repo != "galaxia" {
		t.Fatalf("unexpected first PR: %+v", prs[0])
	}
	if prs[1].Number != 24 || prs[1].State != protocol.PullRequestDraft {
		t.Fatalf("unexpected draft PR: %+v", prs[1])
	}
	if prs[2].Number != 21 || prs[2].State != protocol.PullRequestMerged {
		t.Fatalf("unexpected merged PR: %+v", prs[2])
	}

	// Open PR beats closed PR on the same head branch
	cliPR := matchBranchPR(prs, "feat/cli")
	if cliPR == nil || cliPR.Number != 25 || cliPR.State != protocol.PullRequestOpen {
		t.Fatalf("expected open PR #25 for feat/cli, got %+v", cliPR)
	}
	if draftPR := matchBranchPR(prs, "feat/machines"); draftPR == nil || draftPR.Number != 24 || draftPR.State != protocol.PullRequestDraft {
		t.Fatalf("expected draft PR #24 for feat/machines, got %+v", draftPR)
	}
	// Default branches never match a branch PR
	if mainPR := matchBranchPR(prs, "main"); mainPR != nil {
		t.Fatalf("expected nil PR for main, got %+v", mainPR)
	}
}

func prByNumber(prs []protocol.PullRequestInfo, num int) protocol.PullRequestInfo {
	for _, pr := range prs {
		if pr.Number == num {
			return pr
		}
	}
	return protocol.PullRequestInfo{}
}

func TestComputePRStacksLinearBranchingCycleAndDuplicates(t *testing.T) {
	t.Run("linear 3-PR stack plus standalone PR", func(t *testing.T) {
		prs := []protocol.PullRequestInfo{
			{Number: 101, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/layer-1", BaseBranch: "main"},
			{Number: 102, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/layer-2", BaseBranch: "feat/layer-1"},
			{Number: 103, FullRepo: "example-org/demo", State: protocol.PullRequestDraft, HeadBranch: "feat/layer-3", BaseBranch: "feat/layer-2"},
			{Number: 104, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "chore/docs", BaseBranch: "main"},
		}
		computePRStacks(prs)

		p1 := prByNumber(prs, 101)
		p2 := prByNumber(prs, 102)
		p3 := prByNumber(prs, 103)
		p4 := prByNumber(prs, 104)

		if p1.StackID != "stack-101" || p1.StackPosition != 1 || p1.StackSize != 3 || p1.StackParentNumber != 0 {
			t.Fatalf("unexpected p1 stack: %+v", p1)
		}
		if p2.StackID != "stack-101" || p2.StackPosition != 2 || p2.StackSize != 3 || p2.StackParentNumber != 101 {
			t.Fatalf("unexpected p2 stack: %+v", p2)
		}
		if p3.StackID != "stack-101" || p3.StackPosition != 3 || p3.StackSize != 3 || p3.StackParentNumber != 102 {
			t.Fatalf("unexpected p3 stack: %+v", p3)
		}
		if p4.StackID != "" || p4.StackPosition != 0 || p4.StackSize != 0 || p4.StackParentNumber != 0 {
			t.Fatalf("standalone PR should not be stacked: %+v", p4)
		}
	})

	t.Run("branching stack", func(t *testing.T) {
		prs := []protocol.PullRequestInfo{
			{Number: 10, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/base", BaseBranch: "main"},
			{Number: 11, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/left", BaseBranch: "feat/base"},
			{Number: 12, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/right", BaseBranch: "feat/base"},
			{Number: 13, FullRepo: "example-org/demo", State: protocol.PullRequestDraft, HeadBranch: "feat/left-top", BaseBranch: "feat/left"},
		}
		computePRStacks(prs)

		p10 := prByNumber(prs, 10)
		p11 := prByNumber(prs, 11)
		p12 := prByNumber(prs, 12)
		p13 := prByNumber(prs, 13)

		if p10.StackID != "stack-10" || p10.StackPosition != 1 || p10.StackSize != 4 || p10.StackParentNumber != 0 {
			t.Fatalf("unexpected root: %+v", p10)
		}
		if p11.StackID != "stack-10" || p11.StackPosition != 2 || p11.StackSize != 4 || p11.StackParentNumber != 10 {
			t.Fatalf("unexpected left child: %+v", p11)
		}
		if p12.StackID != "stack-10" || p12.StackPosition != 2 || p12.StackSize != 4 || p12.StackParentNumber != 10 {
			t.Fatalf("unexpected right child: %+v", p12)
		}
		if p13.StackID != "stack-10" || p13.StackPosition != 3 || p13.StackSize != 4 || p13.StackParentNumber != 11 {
			t.Fatalf("unexpected left-top grandchild: %+v", p13)
		}
	})

	t.Run("cycle safety", func(t *testing.T) {
		prs := []protocol.PullRequestInfo{
			{Number: 1, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "cyc/a", BaseBranch: "cyc/b"},
			{Number: 2, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "cyc/b", BaseBranch: "cyc/a"},
			{Number: 3, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "cyc/c", BaseBranch: "cyc/a"},
		}
		computePRStacks(prs)
		for _, pr := range prs {
			if pr.StackID != "" || pr.StackPosition != 0 || pr.StackSize != 0 || pr.StackParentNumber != 0 {
				t.Fatalf("cyclic PR #%d should not receive bogus stack metadata: %+v", pr.Number, pr)
			}
		}
	})

	t.Run("closed and duplicate head branches prefer active PR", func(t *testing.T) {
		prs := []protocol.PullRequestInfo{
			{Number: 20, FullRepo: "example-org/demo", State: protocol.PullRequestClosed, HeadBranch: "feat/a", BaseBranch: "main"},
			{Number: 21, FullRepo: "example-org/demo", State: protocol.PullRequestMerged, HeadBranch: "feat/a", BaseBranch: "main"},
			{Number: 22, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/a", BaseBranch: "main"},
			{Number: 23, FullRepo: "example-org/demo", State: protocol.PullRequestClosed, HeadBranch: "feat/b", BaseBranch: "feat/a"},
			{Number: 24, FullRepo: "example-org/demo", State: protocol.PullRequestOpen, HeadBranch: "feat/b", BaseBranch: "feat/a"},
		}
		computePRStacks(prs)

		p20 := prByNumber(prs, 20)
		p21 := prByNumber(prs, 21)
		p22 := prByNumber(prs, 22)
		p23 := prByNumber(prs, 23)
		p24 := prByNumber(prs, 24)

		if p20.StackID != "" || p21.StackID != "" || p23.StackID != "" {
			t.Fatalf("superseded/closed PRs should not join stack: p20=%+v p21=%+v p23=%+v", p20, p21, p23)
		}
		if p22.StackID != "stack-22" || p22.StackPosition != 1 || p22.StackSize != 2 {
			t.Fatalf("open root #22 should win stack: %+v", p22)
		}
		if p24.StackID != "stack-22" || p24.StackPosition != 2 || p24.StackSize != 2 || p24.StackParentNumber != 22 {
			t.Fatalf("open child #24 should link to #22: %+v", p24)
		}
	})
}

func TestParseGHPRListChecksStateAndStacks(t *testing.T) {
	raw := `[
		{
			"number": 50,
			"title": "[1/2] Base layer",
			"url": "https://github.com/example-org/demo/pull/50",
			"state": "OPEN",
			"headRefName": "stack/base",
			"baseRefName": "main",
			"statusCheckRollup": [
				{"status": "COMPLETED", "conclusion": "SUCCESS"},
				{"status": "COMPLETED", "conclusion": "SKIPPED"}
			]
		},
		{
			"number": 51,
			"title": "[2/2] Top layer",
			"url": "https://github.com/example-org/demo/pull/51",
			"state": "OPEN",
			"headRefName": "stack/top",
			"baseRefName": "stack/base",
			"statusCheckRollup": [
				{"status": "COMPLETED", "conclusion": "SUCCESS"},
				{"status": "IN_PROGRESS", "conclusion": ""}
			]
		},
		{
			"number": 52,
			"title": "Failing checks",
			"url": "https://github.com/example-org/demo/pull/52",
			"state": "OPEN",
			"headRefName": "fix/broken",
			"baseRefName": "main",
			"statusCheckRollup": [
				{"status": "IN_PROGRESS", "conclusion": ""},
				{"status": "COMPLETED", "conclusion": "FAILURE"}
			]
		},
		{
			"number": 53,
			"title": "No checks",
			"url": "https://github.com/example-org/demo/pull/53",
			"state": "OPEN",
			"headRefName": "chore/empty",
			"baseRefName": "main"
		}
	]`

	prs, repo := parseGHPRListJSON([]byte(raw), "")
	if repo != "example-org/demo" || len(prs) != 4 {
		t.Fatalf("unexpected parse result: repo=%q len=%d", repo, len(prs))
	}

	p50 := prByNumber(prs, 50)
	p51 := prByNumber(prs, 51)
	p52 := prByNumber(prs, 52)
	p53 := prByNumber(prs, 53)

	if p50.ChecksState != "passing" || p50.StackID != "stack-50" || p50.StackPosition != 1 || p50.StackSize != 2 {
		t.Fatalf("unexpected #50: %+v", p50)
	}
	if p51.ChecksState != "pending" || p51.StackID != "stack-50" || p51.StackPosition != 2 || p51.StackSize != 2 || p51.StackParentNumber != 50 {
		t.Fatalf("unexpected #51: %+v", p51)
	}
	if p52.ChecksState != "failing" || p52.StackID != "" {
		t.Fatalf("unexpected #52: %+v", p52)
	}
	if p53.ChecksState != "none" {
		t.Fatalf("unexpected #53: %+v", p53)
	}

	// Verify StatusContext variants (state field without status/conclusion).
	if got := deriveChecksState([]rawGHCheck{{State: "EXPECTED"}}); got != "pending" {
		t.Fatalf("expected pending for EXPECTED state, got %q", got)
	}
	if got := deriveChecksState([]rawGHCheck{{Conclusion: "TIMED_OUT"}}); got != "failing" {
		t.Fatalf("expected failing for TIMED_OUT, got %q", got)
	}
	if got := deriveChecksState([]rawGHCheck{{State: "NEUTRAL"}}); got != "passing" {
		t.Fatalf("expected passing for NEUTRAL, got %q", got)
	}
}

func TestScopeBotPRs(t *testing.T) {
	pr := func(num int, head string) protocol.PullRequestInfo {
		return protocol.PullRequestInfo{
			Number:     num,
			FullRepo:   "Acme/Orbit",
			URL:        "https://github.com/Acme/Orbit/pull/" + strconv.Itoa(num),
			State:      protocol.PullRequestOpen,
			HeadBranch: head,
			BaseBranch: "main",
			// Stale annotation from the unscoped list must not leak through.
			MatchedThreadIDs: []string{"stale"},
		}
	}
	inRepo := func(p protocol.PullRequestInfo, fullRepo string) protocol.PullRequestInfo {
		p.FullRepo = fullRepo
		p.URL = "https://github.com/" + fullRepo + "/pull/" + strconv.Itoa(p.Number)
		return p
	}
	threadsByBranch := map[string][]string{
		crewBranchKey("acme/orbit", "bot/crew-a"): {"th-a"}, // repo key is case-insensitive
		crewBranchKey("Acme/Orbit", "bot/shared"): {"th-b", "th-c"},
		crewBranchKey("Acme/Orbit", "main"):       {"th-default"}, // defensive: shared branches never match
		crewBranchKey("Acme/Orbit", "develop"):    {"th-develop"},
		crewBranchKey("Acme/Orbit", "Release"):    {"th-release"},
	}
	linked := []db.BotLinkedPR{
		{IssueCode: "ORB-1", PRURL: "https://github.com/acme/orbit/pull/30/", Repo: "acme/orbit", PRNumber: 30}, // URL case + trailing slash
		{IssueCode: "ORB-2", PRURL: "https://example.com/mirror/31", Repo: "ACME/orbit", PRNumber: 31},          // repo#number only
		{IssueCode: "ORB-3", PRURL: "https://github.com/acme/orbit/pull/10"},                                    // also branch-matched
		{IssueCode: "ORB-4", PRURL: "https://github.com/acme/orbit/pull/10"},                                    // two issues, one PR
		{IssueCode: "ORB-9", PRURL: "https://github.com/other/repo/pull/30"},                                    // same number, other repo
	}

	cases := []struct {
		name        string
		in          protocol.PullRequestInfo
		keep        bool
		wantThreads []string
		wantIssues  []string
	}{
		{"crew branch", pr(10, "bot/crew-a"), true, []string{"th-a"}, []string{"ORB-3", "ORB-4"}},
		{"shared branch", pr(11, "bot/shared"), true, []string{"th-b", "th-c"}, nil},
		{"unrelated branch", pr(12, "someone/else"), false, nil, nil},
		{"default branch head", pr(13, "main"), false, nil, nil},
		{"develop branch head", pr(14, "develop"), false, nil, nil},
		{"release branch head", pr(15, "Release"), false, nil, nil},
		{"crew branch name in another repo", inRepo(pr(16, "bot/crew-a"), "other/repo"), false, nil, nil},
		{"crew branch with unknown repo", inRepo(pr(17, "bot/crew-a"), ""), false, nil, nil},
		{"issue-linked by url", pr(30, "feature/x"), true, nil, []string{"ORB-1"}},
		{"issue-linked by repo#number", pr(31, "feature/y"), true, nil, []string{"ORB-2"}},
	}
	in := make([]protocol.PullRequestInfo, len(cases))
	for i, c := range cases {
		in[i] = c.in
	}
	out := scopeBotPRs(in, threadsByBranch, linked)

	byNum := make(map[int]protocol.PullRequestInfo, len(out))
	order := make([]int, 0, len(out))
	for _, p := range out {
		byNum[p.Number] = p
		order = append(order, p.Number)
	}
	if got, want := fmt.Sprint(order), "[10 11 30 31]"; got != want {
		t.Fatalf("kept order = %s, want %s", got, want)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, kept := byNum[c.in.Number]
			if kept != c.keep {
				t.Fatalf("kept = %v, want %v", kept, c.keep)
			}
			if !kept {
				return
			}
			if fmt.Sprint(got.MatchedThreadIDs) != fmt.Sprint(c.wantThreads) {
				t.Fatalf("MatchedThreadIDs = %v, want %v", got.MatchedThreadIDs, c.wantThreads)
			}
			if fmt.Sprint(got.MatchedIssueCodes) != fmt.Sprint(c.wantIssues) {
				t.Fatalf("MatchedIssueCodes = %v, want %v", got.MatchedIssueCodes, c.wantIssues)
			}
		})
	}
	if in[0].MatchedIssueCodes != nil || fmt.Sprint(in[0].MatchedThreadIDs) != "[stale]" {
		t.Fatalf("input slice was modified: %+v", in[0])
	}
	if got := scopeBotPRs(in, nil, nil); len(got) != 0 {
		t.Fatalf("no crew branches and no links should keep nothing, got %d", len(got))
	}
}
