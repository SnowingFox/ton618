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

func openIssuesTestStore(t *testing.T) *db.DB {
	t.Helper()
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
	return store
}

// eventsOfKind filters events by kind.
func eventsOfKind(evs []protocol.IssueEvent, kind protocol.IssueEventKind) []protocol.IssueEvent {
	var out []protocol.IssueEvent
	for _, ev := range evs {
		if ev.Kind == kind {
			out = append(out, ev)
		}
	}
	return out
}

func kindsOf(evs []protocol.IssueEvent) []protocol.IssueEventKind {
	out := make([]protocol.IssueEventKind, len(evs))
	for i, ev := range evs {
		out[i] = ev.Kind
	}
	return out
}

func TestIssueEventsPostgresIntegration(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Name:        "Events " + suffix,
		Cwd:         "/tmp/events-" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	mkThread := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID,
			ProjectID:   proj.ID,
			TargetID:    db.DefaultLocalTargetID,
			Title:       title,
			Harness:     protocol.HarnessClaudeCode,
			IsCaptain:   captain,
			CaptainID:   captainID,
		})
		if err != nil {
			t.Fatalf("CreateThread %s: %v", title, err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	bot := mkThread("Events Bot "+suffix, true, "")
	crewA := mkThread("Crew A "+suffix, false, bot.ID)
	crewB := mkThread("Crew B "+suffix, false, bot.ID)

	botActor := db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title}
	botCtx := db.WithIssueActor(ctx, botActor)
	userCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})

	mkIssue := func(c context.Context, iss protocol.Issue) protocol.Issue {
		t.Helper()
		iss.WorkspaceID = db.DefaultWorkspaceID
		iss.ProjectID = proj.ID
		created, err := store.CreateIssue(c, iss)
		if err != nil {
			t.Fatalf("CreateIssue %q: %v", iss.Title, err)
		}
		t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, created.ID) })
		return created
	}
	events := func(issueID, filter string) []protocol.IssueEvent {
		t.Helper()
		evs, err := store.ListIssueEvents(ctx, issueID, filter, 0)
		if err != nil {
			t.Fatalf("ListIssueEvents: %v", err)
		}
		return evs
	}

	// Create: created, parent_set + sub_issue_added, assignee_changed. Legacy priority folds.
	parentA := mkIssue(userCtx, protocol.Issue{Title: "Parent A", CaptainID: bot.ID})
	parentB := mkIssue(userCtx, protocol.Issue{Title: "Parent B"})
	child := mkIssue(botCtx, protocol.Issue{
		Title:            "Child",
		ParentIssueID:    parentA.ID,
		AssignedThreadID: crewA.ID,
		Priority:         "medium",
		DueAt:            "2027-01-15",
	})
	if child.Priority != protocol.IssuePriorityNormal {
		t.Fatalf("legacy medium priority should fold to normal, got %q", child.Priority)
	}
	if child.DueAt != "2027-01-15T00:00:00Z" {
		t.Fatalf("dueAt YYYY-MM-DD should store start of day UTC, got %q", child.DueAt)
	}

	childEvs := events(child.ID, "")
	if got := kindsOf(childEvs); len(got) != 3 || got[0] != protocol.IssueEventCreated ||
		got[1] != protocol.IssueEventParentSet || got[2] != protocol.IssueEventAssigneeChanged {
		t.Fatalf("create events = %v", got)
	}
	for _, ev := range childEvs {
		if ev.ActorKind != protocol.IssueActorBot || ev.ActorID != bot.ID || ev.ActorName != bot.Title {
			t.Fatalf("event %s actor = %s/%s/%s, want bot", ev.Kind, ev.ActorKind, ev.ActorID, ev.ActorName)
		}
	}
	if ps := childEvs[1]; ps.To != parentA.Code || ps.From != "" {
		t.Fatalf("parent_set on create = %+v", ps)
	}
	if as := childEvs[2]; as.To != crewA.ID || as.Data["threadCode"] != crewA.Code || as.Data["threadTitle"] != crewA.Title {
		t.Fatalf("assignee_changed on create = %+v", as)
	}
	if added := eventsOfKind(events(parentA.ID, ""), protocol.IssueEventSubIssueAdded); len(added) != 1 ||
		added[0].Data["subIssueCode"] != child.Code || added[0].Data["subIssueTitle"] != child.Title {
		t.Fatalf("sub_issue_added on parent A = %+v", added)
	}
	// The assignee link exists but no separate linked event was written for it.
	if len(child.Links) != 1 || len(eventsOfKind(childEvs, protocol.IssueEventLinked)) != 0 {
		t.Fatalf("assignee link should exist without a linked event: links=%+v", child.Links)
	}

	// Update: one event per changed field, actor from ctx.
	upd := child
	upd.Title = "Child renamed"
	upd.Description = "now with a description"
	upd.Status = protocol.IssueStatusNeedsYou
	upd.Priority = protocol.IssuePriorityUrgent
	upd.DueAt = "2027-02-01T12:30:00+02:00"
	upd.Labels = []string{"backend"}
	upd.AssignedThreadID = crewB.ID
	upd.ParentIssueID = parentB.ID
	updated, err := store.UpdateIssue(userCtx, upd)
	if err != nil {
		t.Fatalf("UpdateIssue: %v", err)
	}
	if updated.Status != protocol.IssueStatusNeedsYou || !updated.NeedsYou {
		t.Fatalf("needs_you status not stored/derived: %+v", updated)
	}
	if updated.DueAt != "2027-02-01T10:30:00Z" {
		t.Fatalf("dueAt RFC3339 should be stored as UTC, got %q", updated.DueAt)
	}

	after := events(child.ID, "")[3:]
	wantKinds := []protocol.IssueEventKind{
		protocol.IssueEventTitleChanged, protocol.IssueEventDescriptionEdited, protocol.IssueEventStatusChanged,
		protocol.IssueEventPriorityChanged, protocol.IssueEventDueChanged, protocol.IssueEventLabelsChanged,
		protocol.IssueEventAssigneeChanged, protocol.IssueEventParentSet,
	}
	if got := kindsOf(after); len(got) != len(wantKinds) {
		t.Fatalf("update events = %v, want %v", got, wantKinds)
	}
	for i, ev := range after {
		if ev.Kind != wantKinds[i] {
			t.Fatalf("update event %d = %s, want %s (all: %v)", i, ev.Kind, wantKinds[i], kindsOf(after))
		}
		if ev.ActorKind != protocol.IssueActorUser || ev.ActorID != db.DefaultUserID || ev.ActorName != "Owner" {
			t.Fatalf("update event %s actor = %+v", ev.Kind, ev)
		}
	}
	checks := []struct {
		kind     protocol.IssueEventKind
		from, to string
	}{
		{protocol.IssueEventTitleChanged, "Child", "Child renamed"},
		{protocol.IssueEventDescriptionEdited, "", ""},
		{protocol.IssueEventStatusChanged, "todo", "needs_you"},
		{protocol.IssueEventPriorityChanged, "normal", "urgent"},
		{protocol.IssueEventDueChanged, "2027-01-15T00:00:00Z", "2027-02-01T10:30:00Z"},
		{protocol.IssueEventAssigneeChanged, crewA.ID, crewB.ID},
		{protocol.IssueEventParentSet, parentA.Code, parentB.Code},
	}
	for _, c := range checks {
		evs := eventsOfKind(after, c.kind)
		if len(evs) != 1 || evs[0].From != c.from || evs[0].To != c.to {
			t.Errorf("%s = %+v, want from %q to %q", c.kind, evs, c.from, c.to)
		}
	}
	if lc := eventsOfKind(after, protocol.IssueEventLabelsChanged); len(lc) == 1 {
		if added, _ := lc[0].Data["added"].([]any); len(added) != 1 || added[0] != "backend" {
			t.Errorf("labels_changed data = %+v", lc[0].Data)
		}
	}
	if ac := eventsOfKind(after, protocol.IssueEventAssigneeChanged); len(ac) == 1 &&
		(ac[0].Data["threadCode"] != crewB.Code || ac[0].Data["fromThreadCode"] != crewA.Code) {
		t.Errorf("assignee_changed data = %+v", ac[0].Data)
	}
	if removed := eventsOfKind(events(parentA.ID, ""), protocol.IssueEventSubIssueRemoved); len(removed) != 1 || removed[0].Data["subIssueCode"] != child.Code {
		t.Errorf("sub_issue_removed on parent A = %+v", removed)
	}
	if added := eventsOfKind(events(parentB.ID, ""), protocol.IssueEventSubIssueAdded); len(added) != 1 {
		t.Errorf("sub_issue_added on parent B = %+v", added)
	}

	// A no-op update writes nothing.
	n := len(events(child.ID, ""))
	if _, err := store.UpdateIssue(userCtx, updated); err != nil {
		t.Fatalf("UpdateIssue no-op: %v", err)
	}
	if got := len(events(child.ID, "")); got != n {
		t.Fatalf("no-op update wrote %d events", got-n)
	}

	// Clearing due date: due_changed to "".
	cleared := updated
	cleared.DueAt = ""
	cleared.Status = protocol.IssueStatusInProgress
	cleared, err = store.UpdateIssue(userCtx, cleared)
	if err != nil {
		t.Fatalf("UpdateIssue clear due: %v", err)
	}
	if cleared.DueAt != "" {
		t.Fatalf("dueAt not cleared: %q", cleared.DueAt)
	}
	if dc := eventsOfKind(events(child.ID, ""), protocol.IssueEventDueChanged); len(dc) != 2 || dc[1].To != "" || dc[1].From != "2027-02-01T10:30:00Z" {
		t.Fatalf("due cleared event = %+v", dc)
	}
	if _, err := store.UpdateIssue(userCtx, protocol.Issue{ID: child.ID, Title: "x", DueAt: "next week"}); err == nil {
		t.Fatal("invalid due date should fail")
	}

	// NeedsYou derived from the assigned thread awaiting the owner; status filter matches it.
	if cleared.NeedsYou {
		t.Fatalf("in_progress issue with idle assignee should not need you")
	}
	if err := store.UpdateThreadStatus(ctx, crewB.ID, protocol.ThreadStatusAwaitingQuestion); err != nil {
		t.Fatalf("UpdateThreadStatus: %v", err)
	}
	got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, child.ID)
	if err != nil || !got.NeedsYou || got.Status != protocol.IssueStatusInProgress {
		t.Fatalf("NeedsYou not derived from awaiting_question: %+v err=%v", got, err)
	}
	needsYou, err := store.ListIssues(ctx, db.IssueFilter{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, Status: "needs_you"})
	if err != nil || len(needsYou) != 1 || needsYou[0].ID != child.ID {
		t.Fatalf("status=needs_you list = %+v err=%v", needsYou, err)
	}
	open, err := store.ListIssues(ctx, db.IssueFilter{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, Status: "open"})
	if err != nil || len(open) != 3 {
		t.Fatalf("status=open list = %d issues err=%v", len(open), err)
	}
	doneIss := cleared
	doneIss.Status = protocol.IssueStatusDone
	if doneIss, err = store.UpdateIssue(ctx, doneIss); err != nil || doneIss.NeedsYou {
		t.Fatalf("done issue must not need you: %+v err=%v", doneIss, err)
	}

	// Links: linked / unlinked with data; PRCount; re-adding writes nothing; default actor = system.
	prLink, err := store.AddIssueLink(botCtx, protocol.IssueLink{
		IssueID: parentA.ID, Kind: protocol.IssueLinkPR, Repo: "acme/orbit", PRNumber: 7,
		PRURL: "https://github.com/acme/orbit/pull/7",
	})
	if err != nil {
		t.Fatalf("AddIssueLink pr: %v", err)
	}
	if _, err := store.AddIssueLink(botCtx, protocol.IssueLink{IssueID: parentA.ID, Kind: protocol.IssueLinkPR, PRURL: "https://github.com/acme/orbit/pull/7"}); err != nil {
		t.Fatalf("AddIssueLink pr again: %v", err)
	}
	thLink, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: parentA.ID, Kind: protocol.IssueLinkThread, ThreadID: crewA.ID})
	if err != nil {
		t.Fatalf("AddIssueLink thread: %v", err)
	}
	pa, err := store.GetIssue(ctx, db.DefaultWorkspaceID, parentA.ID)
	if err != nil || pa.PRCount != 1 {
		t.Fatalf("PRCount = %d err=%v", pa.PRCount, err)
	}
	linked := eventsOfKind(events(parentA.ID, ""), protocol.IssueEventLinked)
	if len(linked) != 2 {
		t.Fatalf("linked events = %+v", linked)
	}
	if l := linked[0]; l.ActorKind != protocol.IssueActorBot || l.Data["prUrl"] != prLink.PRURL || l.Data["repo"] != "acme/orbit" || l.Data["prNumber"] != float64(7) {
		t.Fatalf("pr linked event = %+v", l)
	}
	if l := linked[1]; l.ActorKind != protocol.IssueActorSystem || l.Data["kind"] != "thread" || l.Data["threadCode"] != crewA.Code {
		t.Fatalf("thread linked event = %+v", l)
	}
	if err := store.RemoveIssueLink(userCtx, parentA.ID, thLink.ID); err != nil {
		t.Fatalf("RemoveIssueLink: %v", err)
	}
	if ul := eventsOfKind(events(parentA.ID, ""), protocol.IssueEventUnlinked); len(ul) != 1 ||
		ul[0].ActorKind != protocol.IssueActorUser || ul[0].Data["threadId"] != crewA.ID || ul[0].Data["threadTitle"] != crewA.Title {
		t.Fatalf("unlinked event = %+v", ul)
	}

	// Comments: commented with comment id, actor = author; filters.
	comment, err := store.AddIssueComment(userCtx, protocol.IssueComment{
		IssueID: parentA.ID, AuthorKind: "thread", AuthorID: crewA.ID, AuthorName: crewA.Title, Body: "ping @" + bot.Title,
	})
	if err != nil {
		t.Fatalf("AddIssueComment: %v", err)
	}
	commented := events(parentA.ID, db.IssueEventFilterComments)
	if len(commented) != 1 || commented[0].CommentID != comment.ID || commented[0].ActorKind != protocol.IssueActorThread ||
		commented[0].ActorID != crewA.ID || commented[0].Data["body"] != comment.Body {
		t.Fatalf("comments filter = %+v", commented)
	}
	for _, ev := range events(parentA.ID, db.IssueEventFilterAgents) {
		if ev.ActorKind == protocol.IssueActorUser {
			t.Fatalf("agents filter returned a user event: %+v", ev)
		}
	}
	if _, err := store.ListIssueEvents(ctx, parentA.ID, "bogus", 0); err == nil {
		t.Fatal("bogus filter should fail")
	}

	// Detail carries the timeline oldest first.
	detail, err := store.GetIssueDetail(ctx, db.DefaultWorkspaceID, parentA.ID)
	if err != nil || len(detail.Events) == 0 || detail.Events[0].Kind != protocol.IssueEventCreated {
		t.Fatalf("detail events = %+v err=%v", detail.Events, err)
	}

	// Mentions and bot-assignee filters.
	mentioned, err := store.ListIssues(ctx, db.IssueFilter{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, MentionTokens: []string{bot.Title, bot.Code}})
	if err != nil || len(mentioned) != 1 || mentioned[0].ID != parentA.ID {
		t.Fatalf("mentions filter = %+v err=%v", mentioned, err)
	}
	byBot, err := store.ListIssues(ctx, db.IssueFilter{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, AssigneeBotID: bot.ID})
	if err != nil || len(byBot) != 1 || byBot[0].ID != parentA.ID {
		t.Fatalf("assignee bot filter = %+v err=%v", byBot, err)
	}

	// Bot linked PRs: via captain_id (parent A) and via crew assignment (child, assigned to crew B).
	if _, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: child.ID, Kind: protocol.IssueLinkPR, Repo: "acme/orbit", PRNumber: 9, PRURL: "https://github.com/acme/orbit/pull/9"}); err != nil {
		t.Fatalf("AddIssueLink child pr: %v", err)
	}
	if _, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: parentB.ID, Kind: protocol.IssueLinkPR, PRURL: "https://github.com/acme/orbit/pull/11"}); err != nil {
		t.Fatalf("AddIssueLink unrelated pr: %v", err)
	}
	botPRs, err := store.ListBotLinkedPRs(ctx, db.DefaultWorkspaceID, bot.ID)
	if err != nil || len(botPRs) != 2 {
		t.Fatalf("ListBotLinkedPRs = %+v err=%v", botPRs, err)
	}
	gotCodes := map[string]int{}
	for _, p := range botPRs {
		gotCodes[p.IssueCode] = p.PRNumber
	}
	if gotCodes[parentA.Code] != 7 || gotCodes[child.Code] != 9 {
		t.Fatalf("ListBotLinkedPRs codes = %+v", gotCodes)
	}

	// GitHub import: created then per-field changes as system.
	ghURL := "https://github.com/acme/orbit/issues/ev-" + suffix
	gh, err := store.UpsertGitHubIssue(userCtx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, Title: "Upstream", GitHubIssueURL: ghURL})
	if err != nil {
		t.Fatalf("UpsertGitHubIssue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, gh.ID) })
	if _, err := store.UpsertGitHubIssue(userCtx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, Title: "Upstream v2", Status: protocol.IssueStatusDone, GitHubIssueURL: ghURL}); err != nil {
		t.Fatalf("UpsertGitHubIssue update: %v", err)
	}
	ghEvs := events(gh.ID, "")
	if got := kindsOf(ghEvs); len(got) != 3 || got[0] != protocol.IssueEventCreated || got[1] != protocol.IssueEventTitleChanged || got[2] != protocol.IssueEventStatusChanged {
		t.Fatalf("github import events = %v", got)
	}
	for _, ev := range ghEvs {
		if ev.ActorKind != protocol.IssueActorSystem {
			t.Fatalf("github import event actor = %+v", ev)
		}
	}
}

// TestUpdateIssueFieldsPatchesOnlySetFields: two patches built from the same stale read (one
// changes the status, the other the title) both survive, and the event log records only the
// fields each patch really changed (no fake revert of the other patch's field).
func TestUpdateIssueFieldsPatchesOnlySetFields(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]
	userCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	botCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: "bot-" + suffix, Name: "Bot"})

	iss, err := store.CreateIssue(userCtx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Patch me " + suffix, Labels: []string{"a"}})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	stale, err := store.GetIssue(ctx, db.DefaultWorkspaceID, iss.ID)
	if err != nil {
		t.Fatal(err)
	}

	status := protocol.IssueStatusInReview
	if _, err := store.UpdateIssueFields(botCtx, db.DefaultWorkspaceID, stale.Code, db.IssuePatch{Status: &status}); err != nil {
		t.Fatalf("patch status: %v", err)
	}
	title := "Patched title " + suffix
	got, err := store.UpdateIssueFields(userCtx, db.DefaultWorkspaceID, stale.ID, db.IssuePatch{Title: &title})
	if err != nil {
		t.Fatalf("patch title: %v", err)
	}
	if got.Status != protocol.IssueStatusInReview || got.Title != title || len(got.Labels) != 1 || got.Labels[0] != "a" {
		t.Fatalf("both patches should survive and untouched fields stay: %+v", got)
	}

	evs, err := store.ListIssueEvents(ctx, iss.ID, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	after := evs[1:] // [0] is created
	if k := kindsOf(after); len(k) != 2 || k[0] != protocol.IssueEventStatusChanged || k[1] != protocol.IssueEventTitleChanged {
		t.Fatalf("events after create = %v, want [status_changed title_changed]", k)
	}
	if after[0].From != "todo" || after[0].To != "in_review" || after[0].ActorKind != protocol.IssueActorBot {
		t.Fatalf("status event = %+v", after[0])
	}
	if after[1].To != title || after[1].ActorKind != protocol.IssueActorUser {
		t.Fatalf("title event = %+v", after[1])
	}

	// An empty patch writes nothing; an unknown issue is not found; validation still applies.
	if _, err := store.UpdateIssueFields(userCtx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{}); err != nil {
		t.Fatalf("empty patch: %v", err)
	}
	if evs2, _ := store.ListIssueEvents(ctx, iss.ID, "", 0); len(evs2) != len(evs) {
		t.Fatalf("empty patch wrote %d events", len(evs2)-len(evs))
	}
	if _, err := store.UpdateIssueFields(userCtx, db.DefaultWorkspaceID, "NOPE-999999", db.IssuePatch{Title: &title}); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("unknown issue: err=%v, want ErrNotFound", err)
	}
	empty := "  "
	if _, err := store.UpdateIssueFields(userCtx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Title: &empty}); err == nil {
		t.Fatal("blank title should fail")
	}
	selfParent := iss.ID
	if _, err := store.UpdateIssueFields(userCtx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{ParentIssueID: &selfParent}); err == nil {
		t.Fatal("self parent should fail")
	}

	// UpdateIssueWith sees the locked row: "set captain only when empty" keeps an existing one.
	mkBot := func(name string) string {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
			Title: name + " " + suffix, Harness: protocol.HarnessClaudeCode, IsCaptain: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th.ID
	}
	firstBot, otherBot := mkBot("First bot"), mkBot("Other bot")
	captain := firstBot
	setIfEmpty := func(cur protocol.Issue) db.IssuePatch {
		if cur.CaptainID != "" {
			return db.IssuePatch{}
		}
		return db.IssuePatch{CaptainID: &captain}
	}
	if got, err = store.UpdateIssueWith(userCtx, db.DefaultWorkspaceID, iss.ID, setIfEmpty); err != nil || got.CaptainID != captain {
		t.Fatalf("captain set when empty: %+v err=%v", got, err)
	}
	captain = otherBot
	if got, err = store.UpdateIssueWith(userCtx, db.DefaultWorkspaceID, iss.ID, setIfEmpty); err != nil || got.CaptainID != firstBot {
		t.Fatalf("existing captain must be kept: %+v err=%v", got, err)
	}
}

// TestNeedsYouClearedByOwnerComment: an owner comment on a needs_you issue sends it back to
// in_progress (assigned) or todo (unassigned) with a status_changed event by the commenter;
// agent comments and comments on other statuses change nothing.
func TestNeedsYouClearedByOwnerComment(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	crew, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "NY crew " + suffix, Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })

	mk := func(title string, status protocol.IssueStatus, assigned string) protocol.Issue {
		t.Helper()
		iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: title + " " + suffix, Status: status, AssignedThreadID: assigned})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
		return iss
	}
	comment := func(issueID, kind, authorID string) {
		t.Helper()
		if _, err := store.AddIssueComment(ctx, protocol.IssueComment{IssueID: issueID, AuthorKind: kind, AuthorID: authorID, AuthorName: "Someone", Body: "answer"}); err != nil {
			t.Fatalf("AddIssueComment: %v", err)
		}
	}

	cases := []struct {
		name       string
		status     protocol.IssueStatus
		assigned   string
		authorKind string
		want       protocol.IssueStatus
	}{
		{"owner answers assigned needs_you", protocol.IssueStatusNeedsYou, crew.ID, "user", protocol.IssueStatusInProgress},
		{"owner answers unassigned needs_you", protocol.IssueStatusNeedsYou, "", "user", protocol.IssueStatusTodo},
		{"bot comment keeps needs_you", protocol.IssueStatusNeedsYou, crew.ID, "bot", protocol.IssueStatusNeedsYou},
		{"crew comment keeps needs_you", protocol.IssueStatusNeedsYou, crew.ID, "thread", protocol.IssueStatusNeedsYou},
		{"owner comment on in_review", protocol.IssueStatusInReview, crew.ID, "user", protocol.IssueStatusInReview},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			iss := mk(tc.name, tc.status, tc.assigned)
			comment(iss.ID, tc.authorKind, db.DefaultUserID)
			got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, iss.ID)
			if err != nil || got.Status != tc.want {
				t.Fatalf("status = %q, want %q (err=%v)", got.Status, tc.want, err)
			}
			evs, _ := store.ListIssueEvents(ctx, iss.ID, "", 0)
			changes := eventsOfKind(evs, protocol.IssueEventStatusChanged)
			if tc.want == tc.status {
				if len(changes) != 0 {
					t.Fatalf("unexpected status events: %+v", changes)
				}
				return
			}
			if len(changes) != 1 || changes[0].From != "needs_you" || changes[0].To != string(tc.want) ||
				changes[0].ActorKind != protocol.IssueActorUser || changes[0].ActorID != db.DefaultUserID {
				t.Fatalf("status events = %+v", changes)
			}
			// Event order: commented, then status_changed.
			if k := kindsOf(evs); k[len(k)-2] != protocol.IssueEventCommented || k[len(k)-1] != protocol.IssueEventStatusChanged {
				t.Fatalf("event order = %v", k)
			}
		})
	}
}
