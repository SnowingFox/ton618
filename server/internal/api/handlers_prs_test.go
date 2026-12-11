package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestParseGitHubRepoFromURL(t *testing.T) {
	cases := []struct {
		in        string
		wantFull  string
		wantShort string
	}{
		{"https://github.com/SnowingFox/ton618/pull/137", "SnowingFox/ton618", "ton618"},
		{"git@github.com:SnowingFox/ton618.git", "SnowingFox/ton618", "ton618"},
		{"https://github.com/capy-ai/capy.git", "capy-ai/capy", "capy"},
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
	if prs[0].Number != 25 || prs[0].State != protocol.PullRequestOpen || prs[0].Repo != "ton618" {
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
