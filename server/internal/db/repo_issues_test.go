package db_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestDeriveIssuePrefix(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"ton618", "TON"},
		{"Backend", "BAC"},
		{"my-app", "MYAP"},
		{"Code Review Bot", "CRB"},
		{"Alpha Beta Gamma Delta Epsilon", "ABGD"},
		{"API v2", "APV2"},
		{"Go", "GO"},
		{"123-api-server", "AS"},
		{"12345", "PRJ"},
		{"", "PRJ"},
		{"   ", "PRJ"},
		{"运维", "PRJ"},
		{"a", "PRJ"},
		{"---web---", "WEB"},
	}
	for _, tc := range cases {
		got := db.DeriveIssuePrefix(tc.name)
		if got != tc.want {
			t.Errorf("DeriveIssuePrefix(%q) = %q, want %q", tc.name, got, tc.want)
		}
		if _, err := db.ValidateIssuePrefix(got); err != nil {
			t.Errorf("DeriveIssuePrefix(%q) = %q failed ValidateIssuePrefix: %v", tc.name, got, err)
		}
	}
}

func TestValidateIssuePrefix(t *testing.T) {
	valid := map[string]string{
		"TON":      "TON",
		"ton":      "TON",
		"  ab12  ": "AB12",
		"PRJ":      "PRJ",
		"A1":       "A1",
		"ABCDEFGH": "ABCDEFGH",
	}
	for in, want := range valid {
		got, err := db.ValidateIssuePrefix(in)
		if err != nil {
			t.Errorf("ValidateIssuePrefix(%q) unexpected error: %v", in, err)
		}
		if got != want {
			t.Errorf("ValidateIssuePrefix(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"A",
		"1AB",
		"99",
		"ABCDEFGHI", // 9 chars (> 8)
		"AB-CD",
		"AB_CD",
		"AB CD",
		"运维",
	}
	for _, in := range invalid {
		if got, err := db.ValidateIssuePrefix(in); err == nil {
			t.Errorf("ValidateIssuePrefix(%q) = %q, expected error", in, got)
		}
	}
}

func TestIssueStatusAndPriorityNormalization(t *testing.T) {
	statusCases := []struct {
		raw   string
		want  protocol.IssueStatus
		valid bool
	}{
		{"", protocol.IssueStatusTodo, true},
		{"todo", protocol.IssueStatusTodo, true},
		{" TODO ", protocol.IssueStatusTodo, true},
		{"in_progress", protocol.IssueStatusInProgress, true},
		{"in-progress", protocol.IssueStatusInProgress, true},
		{"In Progress", protocol.IssueStatusInProgress, true},
		{"inprogress", protocol.IssueStatusInProgress, true},
		{"in_review", protocol.IssueStatusInReview, true},
		{"in-review", protocol.IssueStatusInReview, true},
		{"done", protocol.IssueStatusDone, true},
		{"cancelled", protocol.IssueStatusCancelled, true},
		{"canceled", protocol.IssueStatusCancelled, true},
		{"needs_you", protocol.IssueStatusNeedsYou, true},
		{"Needs You", protocol.IssueStatusNeedsYou, true},
		{"open", protocol.IssueStatus("open"), false},
		{"bogus", protocol.IssueStatus("bogus"), false},
	}
	for _, tc := range statusCases {
		got := protocol.NormalizeIssueStatus(tc.raw)
		if got != tc.want {
			t.Errorf("NormalizeIssueStatus(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if protocol.IsValidIssueStatus(got) != tc.valid {
			t.Errorf("IsValidIssueStatus(%q) = %v, want %v", got, !tc.valid, tc.valid)
		}
	}
	if protocol.IsValidIssueStatus("") {
		t.Error("empty IssueStatus must not be valid")
	}

	priorityCases := []struct {
		raw   string
		want  protocol.IssuePriority
		valid bool
	}{
		{"", protocol.IssuePriorityNormal, true},
		{"none", protocol.IssuePriorityNormal, true},
		{"normal", protocol.IssuePriorityNormal, true},
		{"LOW", protocol.IssuePriorityLow, true},
		{"medium", protocol.IssuePriorityNormal, true},
		{"med", protocol.IssuePriorityNormal, true},
		{"high", protocol.IssuePriorityHigh, true},
		{" Urgent ", protocol.IssuePriorityUrgent, true},
		{"p0", protocol.IssuePriority("p0"), false},
	}
	for _, tc := range priorityCases {
		got := protocol.NormalizeIssuePriority(tc.raw)
		if got != tc.want {
			t.Errorf("NormalizeIssuePriority(%q) = %q, want %q", tc.raw, got, tc.want)
		}
		if protocol.IsValidIssuePriority(got) != tc.valid {
			t.Errorf("IsValidIssuePriority(%q) = %v, want %v", got, !tc.valid, tc.valid)
		}
	}
	if protocol.IsValidIssuePriority("") {
		t.Error("empty IssuePriority must not be valid")
	}
}

func TestIssuesRepositoryPostgresIntegration(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("TON618_TEST_DATABASE_URL"))
	if dsn == "" {
		t.Skip("TON618_TEST_DATABASE_URL not set; skipping Postgres integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults: %v", err)
	}

	// 1. Project auto-derived prefix + workspace collision deduplication.
	suffix := uuid.NewString()[:6]
	projName := "Orbit " + suffix
	proj1, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        projName,
		Cwd:         "/tmp/orbit-1-" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject 1: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj1.ID) })
	if proj1.IssuePrefix == "" {
		t.Fatalf("expected non-empty derived IssuePrefix on proj1")
	}

	proj2, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        projName,
		Cwd:         "/tmp/orbit-2-" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject 2: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj2.ID) })
	if proj2.IssuePrefix == "" || proj2.IssuePrefix == proj1.IssuePrefix {
		t.Fatalf("expected deduplicated prefix, got proj1=%q proj2=%q", proj1.IssuePrefix, proj2.IssuePrefix)
	}

	// 2. Thread short code allocation + BotConfig persistence + GetThreadByIDOrCode.
	draftTrue := true
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj1.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Issue Bot " + suffix,
		IsCaptain:   true,
		BotConfig: &protocol.BotConfig{
			CrewHarness:       protocol.HarnessClaudeCode,
			MaxConcurrentCrew: 3,
			BranchPrefix:      "bot/",
			PRDefaultDraft:    &draftTrue,
			EnvVars:           map[string]string{"MODE": "ci"},
		},
	})
	if err != nil {
		t.Fatalf("CreateThread bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	if !strings.HasPrefix(bot.Code, "TH-") {
		t.Fatalf("expected TH-<n> code, got %q", bot.Code)
	}
	if bot.BotConfig == nil || bot.BotConfig.MaxConcurrentCrew != 3 || bot.BotConfig.PRDefaultDraft == nil || !*bot.BotConfig.PRDefaultDraft {
		t.Fatalf("BotConfig not persisted: %+v", bot.BotConfig)
	}

	byCode, err := store.GetThreadByIDOrCode(ctx, db.DefaultWorkspaceID, strings.ToLower(bot.Code))
	if err != nil || byCode.ID != bot.ID {
		t.Fatalf("GetThreadByIDOrCode(%q) = %+v, err=%v", bot.Code, byCode, err)
	}

	// 3. Create root issue (with assigned thread -> auto thread link) and sub-issue.
	root, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID:      db.DefaultWorkspaceID,
		ProjectID:        proj1.ID,
		CaptainID:        bot.ID,
		Title:            "Ship native issues",
		Description:      "End-to-end native issue tracker",
		Status:           protocol.IssueStatusInProgress,
		Priority:         protocol.IssuePriorityHigh,
		AssignedThreadID: bot.ID,
		Labels:           []string{"backend", "backend", "v2"},
	})
	if err != nil {
		t.Fatalf("CreateIssue root: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, root.ID) })
	if root.Code != proj1.IssuePrefix+"-1" || root.Number != 1 {
		t.Fatalf("root code=%q number=%d, want %s-1 / 1", root.Code, root.Number, proj1.IssuePrefix)
	}
	if len(root.Labels) != 2 || len(root.Links) != 1 || root.Links[0].ThreadCode != bot.Code {
		t.Fatalf("root hydration mismatch: labels=%v links=%+v", root.Labels, root.Links)
	}

	sub, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID:   db.DefaultWorkspaceID,
		ProjectID:     proj1.ID,
		ParentIssueID: root.ID,
		Title:         "Write migration 018",
		Status:        protocol.IssueStatusDone,
	})
	if err != nil {
		t.Fatalf("CreateIssue sub: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, sub.ID) })
	if sub.Code != proj1.IssuePrefix+"-2" || sub.Number != 2 {
		t.Fatalf("sub code=%q number=%d", sub.Code, sub.Number)
	}

	// Project-less issue falls back to ISS-<n>.
	wsIssue, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: db.DefaultWorkspaceID,
		Title:       "Workspace chore",
	})
	if err != nil {
		t.Fatalf("CreateIssue workspace-level: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, wsIssue.ID) })
	if !strings.HasPrefix(wsIssue.Code, "ISS-") {
		t.Fatalf("expected ISS-<n>, got %q", wsIssue.Code)
	}

	// 4. Links, comments, detail, filters, and ListIssuesForThread.
	prLink, err := store.AddIssueLink(ctx, protocol.IssueLink{
		IssueID:  root.ID,
		Kind:     protocol.IssueLinkPR,
		Repo:     "acme/orbit",
		PRNumber: 42,
		PRURL:    "https://github.com/acme/orbit/pull/42",
	})
	if err != nil || prLink.PRNumber != 42 {
		t.Fatalf("AddIssueLink PR: %+v err=%v", prLink, err)
	}
	comment, err := store.AddIssueComment(ctx, protocol.IssueComment{
		IssueID:    root.ID,
		AuthorKind: "bot",
		AuthorID:   bot.ID,
		AuthorName: bot.Title,
		Body:       "Migration verified.",
	})
	if err != nil || comment.Body != "Migration verified." {
		t.Fatalf("AddIssueComment: %+v err=%v", comment, err)
	}

	detail, err := store.GetIssueDetail(ctx, db.DefaultWorkspaceID, strings.ToLower(root.Code))
	if err != nil {
		t.Fatalf("GetIssueDetail: %v", err)
	}
	if detail.Issue.SubIssueCount != 1 || detail.Issue.SubIssueDoneCount != 1 || len(detail.Links) != 2 || len(detail.Comments) != 1 || len(detail.SubIssues) != 1 {
		t.Fatalf("unexpected detail: %+v", detail)
	}

	openList, err := store.ListIssues(ctx, db.IssueFilter{
		WorkspaceID: db.DefaultWorkspaceID,
		ProjectID:   proj1.ID,
		Status:      "open",
		RootOnly:    true,
	})
	if err != nil || len(openList) != 1 || openList[0].ID != root.ID {
		t.Fatalf("ListIssues open+rootOnly: %+v err=%v", openList, err)
	}

	forThread, err := store.ListIssuesForThread(ctx, db.DefaultWorkspaceID, bot.ID)
	if err != nil || len(forThread) != 1 || forThread[0].ID != root.ID {
		t.Fatalf("ListIssuesForThread: %+v err=%v", forThread, err)
	}

	if err := store.RemoveIssueLink(ctx, root.ID, prLink.ID); err != nil {
		t.Fatalf("RemoveIssueLink: %v", err)
	}
	if err := store.RemoveIssueLink(ctx, root.ID, prLink.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected ErrNotFound removing already-deleted link, got %v", err)
	}

	// 5. UpsertGitHubIssue (insert then idempotent update).
	ghURL := "https://github.com/acme/orbit/issues/" + suffix
	gh1, err := store.UpsertGitHubIssue(ctx, protocol.Issue{
		WorkspaceID:       db.DefaultWorkspaceID,
		ProjectID:         proj1.ID,
		Title:             "Upstream bug",
		Description:       "v1",
		Status:            protocol.IssueStatusTodo,
		GitHubIssueURL:    ghURL,
		GitHubIssueNumber: 99,
		Labels:            []string{"bug"},
	})
	if err != nil {
		t.Fatalf("UpsertGitHubIssue insert: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, gh1.ID) })

	gh2, err := store.UpsertGitHubIssue(ctx, protocol.Issue{
		WorkspaceID:       db.DefaultWorkspaceID,
		ProjectID:         proj1.ID,
		Title:             "Upstream bug (updated)",
		Description:       "v2",
		Status:            protocol.IssueStatusDone,
		GitHubIssueURL:    ghURL,
		GitHubIssueNumber: 99,
		Labels:            []string{"bug", "fixed"},
	})
	if err != nil {
		t.Fatalf("UpsertGitHubIssue update: %v", err)
	}
	if gh2.ID != gh1.ID || gh2.Code != gh1.Code || gh2.Title != "Upstream bug (updated)" || gh2.Status != protocol.IssueStatusDone {
		t.Fatalf("UpsertGitHubIssue mismatch: gh1=%+v gh2=%+v", gh1, gh2)
	}
}
