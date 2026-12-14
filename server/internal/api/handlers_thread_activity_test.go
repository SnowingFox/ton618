package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestActivityStepSummary(t *testing.T) {
	cases := []struct {
		tool  string
		input map[string]any
		paths []string
		want  string
	}{
		{"Bash", map[string]any{"command": "go test ./internal/api/...\nmore"}, nil, "Bash: go test ./internal/api/... …"},
		{"Edit", map[string]any{"file_path": "/repo/server/internal/api/router.go"}, nil, "Edit: router.go"},
		{"Grep", map[string]any{"pattern": "TurnTokenMayCall", "path": "/repo/server"}, nil, "Grep: TurnTokenMayCall in server"},
		{"Bash", map[string]any{"command": []any{"git", "status"}}, nil, "Bash: git status"},
		{"Edit", nil, []string{"/r/a.go", "/r/b.go", "/r/c.go", "/r/d.go"}, "Edit: a.go, b.go, c.go (+1)"},
		{"", nil, nil, "Tool"},
	}
	for _, tc := range cases {
		if got := activityStepSummary(tc.tool, tc.input, tc.paths); got != tc.want {
			t.Errorf("activityStepSummary(%q) = %q, want %q", tc.tool, got, tc.want)
		}
	}
}

func TestParseActivityTodos(t *testing.T) {
	claude := map[string]any{"todos": []any{
		map[string]any{"content": "Write handler", "status": "completed"},
		map[string]any{"content": "Add tests", "status": "in_progress"},
		map[string]any{"content": "", "status": "pending"},
	}}
	got := parseActivityTodos(claude)
	if len(got) != 2 || got[0].Content != "Write handler" || got[1].Status != "in_progress" {
		t.Fatalf("claude todos: %+v", got)
	}
	codex := map[string]any{"plan": []any{map[string]any{"step": "Explore", "status": "completed"}, map[string]any{"step": "Patch"}}}
	got = parseActivityTodos(codex)
	if len(got) != 2 || got[0].Content != "Explore" || got[1].Status != "pending" {
		t.Fatalf("codex plan: %+v", got)
	}
	if parseActivityTodos(nil) != nil || parseActivityTodos(map[string]any{"x": 1}) != nil {
		t.Fatal("expected nil todos for empty input")
	}
}

func TestActivityTurnElapsed(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	running := activityTurn(protocol.TurnRecord{ID: "t1", Status: protocol.TurnStatusRunning, StartedAt: "2026-12-10T11:58:30Z",
		UserMessage: "  build   it  ", Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadCode: "TH-7"}}, false, now)
	if running.ElapsedMS != 90_000 || running.Prompt != "build it" || running.From != "TH-7" {
		t.Fatalf("running turn: %+v", running)
	}
	dur := int64(4200)
	done := activityTurn(protocol.TurnRecord{ID: "t2", Status: protocol.TurnStatusCompleted, StartedAt: "2026-12-10T11:00:00Z", DurationMS: &dur}, false, now)
	if done.ElapsedMS != 4200 {
		t.Fatalf("completed turn: %+v", done)
	}
	// A live coordinator turn reads as running even if the row lags.
	live := activityTurn(protocol.TurnRecord{ID: "t3", Status: protocol.TurnStatusCompleted, StartedAt: "2026-12-10T11:59:00Z", CompletedAt: "2026-12-10T11:59:30Z"}, true, now)
	if live.Status != protocol.TurnStatusRunning || live.CompletedAt != "" || live.ElapsedMS != 60_000 {
		t.Fatalf("live turn: %+v", live)
	}
}

func TestThreadActivityEndpoint(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	suffix := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])

	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Name: "Activity Test " + suffix, Cwd: t.TempDir(), IssuePrefix: "A" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	bot, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID,
		TargetID: db.DefaultLocalTargetID, Title: "Lead bot", Harness: protocol.HarnessClaudeCode, IsCaptain: true})
	if err != nil {
		t.Fatalf("CreateThread bot: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	crew, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID,
		TargetID: db.DefaultLocalTargetID, Title: "Crew worker", Harness: protocol.HarnessClaudeCode,
		CaptainID: bot.ID, Branch: "feat/activity-" + strings.ToLower(suffix), WorktreePath: "/tmp/wt-activity"})
	if err != nil {
		t.Fatalf("CreateThread crew: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })

	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "old turn", Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	turn, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "Implement the activity endpoint and test it",
		Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	seq := int64(100)
	block := func(b protocol.ChatBlock) {
		t.Helper()
		seq++
		b.ThreadID, b.TurnID, b.Seq = crew.ID, turn.ID, seq
		if b.ID == "" {
			b.ID = uuid.NewString()
		}
		if _, err := store.UpsertBlock(ctx, b); err != nil {
			t.Fatalf("UpsertBlock: %v", err)
		}
	}
	block(protocol.ChatBlock{Kind: protocol.BlockKindText, Content: "Looking at the router first."})
	for i, cmd := range []string{"ls", "cat router.go", "go build ./...", "go vet ./...", "go test ./internal/api", "git status"} {
		block(protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "completed",
			Input: map[string]any{"command": cmd}, Output: strings.Repeat("x", 50_000+i)})
	}
	block(protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: "TodoWrite", Status: "completed",
		Input: map[string]any{"todos": []any{map[string]any{"content": "Write handler", "status": "completed"}, map[string]any{"content": "Write tests", "status": "in_progress"}}}})
	block(protocol.ChatBlock{Kind: protocol.BlockKindToolCall, ToolName: "Write", Status: "running",
		Input: map[string]any{"file_path": "/repo/server/internal/api/handlers_thread_activity.go", "content": strings.Repeat("y", 10_000)}})
	block(protocol.ChatBlock{Kind: protocol.BlockKindText, Content: "Handler done; writing the tests now."})
	block(protocol.ChatBlock{Kind: protocol.BlockKindApproval, ApprovalID: "ap-1", ToolName: "Bash", Status: "pending",
		Input: map[string]any{"command": "rm -rf build"}, Reason: "destructive"})
	block(protocol.ChatBlock{Kind: protocol.BlockKindTask, Task: &protocol.BackgroundTask{ID: "task-1", ThreadID: crew.ID, TurnID: turn.ID,
		Kind: protocol.BackgroundTaskSubagent, Title: "Explore callers", Status: protocol.BackgroundTaskRunning, LiveActivity: "Grep: loadAccessibleThread"}})

	iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, CaptainID: bot.ID,
		Title: "Thread activity endpoint", AssignedThreadID: crew.ID})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	if _, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: iss.ID, Kind: protocol.IssueLinkPR,
		PRURL: "https://github.com/example-org/demo/pull/9", Repo: "example-org/demo", PRNumber: 9}); err != nil {
		t.Fatalf("AddIssueLink: %v", err)
	}

	// An older, finished issue of the same thread: listed after the open one, its PR not shown.
	oldIss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, CaptainID: bot.ID,
		Title: "Earlier piece", AssignedThreadID: crew.ID, Status: protocol.IssueStatusDone})
	if err != nil {
		t.Fatalf("CreateIssue old: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, oldIss.ID) })
	if _, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: oldIss.ID, Kind: protocol.IssueLinkPR,
		PRURL: "https://github.com/example-org/demo/pull/3", Repo: "example-org/demo", PRNumber: 3}); err != nil {
		t.Fatalf("AddIssueLink old: %v", err)
	}

	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for _, ref := range []string{crew.ID, crew.Code, strings.ToLower(crew.Code)} {
		rec := get("/api/threads/" + ref + "/activity")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET activity %s: %d %s", ref, rec.Code, rec.Body)
		}
		if rec.Body.Len() > 6000 {
			t.Fatalf("activity payload should stay small, got %d bytes", rec.Body.Len())
		}
		var act protocol.ThreadActivity
		if err := json.Unmarshal(rec.Body.Bytes(), &act); err != nil {
			t.Fatal(err)
		}
		if act.ThreadID != crew.ID || act.Code != crew.Code || act.Role != "crew" || act.CaptainCode != bot.Code || act.TurnCount != 2 {
			t.Fatalf("header: %+v", act)
		}
		if act.Turn == nil || act.Turn.ID != turn.ID || act.Turn.Prompt != "Implement the activity endpoint and test it" || act.Turn.ElapsedMS <= 0 && act.Turn.Status != protocol.TurnStatusRunning {
			t.Fatalf("turn: %+v", act.Turn)
		}
		if act.LastText != "Handler done; writing the tests now." {
			t.Fatalf("lastText: %q", act.LastText)
		}
		var steps []string
		for _, s := range act.Steps {
			steps = append(steps, s.Summary)
		}
		want := []string{"Bash: go vet ./...", "Bash: go test ./internal/api", "Bash: git status", "Write: handlers_thread_activity.go"}
		if len(steps) != 5 || strings.Join(steps[1:], "|") != strings.Join(want, "|") {
			t.Fatalf("steps: %v", steps)
		}
		if len(act.Todos) != 2 || act.Todos[1].Status != "in_progress" {
			t.Fatalf("todos: %+v", act.Todos)
		}
		if len(act.Pending) != 1 || act.Pending[0].Kind != "approval" || !strings.Contains(act.Pending[0].Summary, "rm -rf build") {
			t.Fatalf("pending: %+v", act.Pending)
		}
		if len(act.Tasks) != 1 || act.Tasks[0].Title != "Explore callers" {
			t.Fatalf("tasks: %+v", act.Tasks)
		}
		if len(act.Issues) != 2 || act.Issues[0].Code != iss.Code || !act.Issues[0].Assigned || act.Issues[1].Code != oldIss.Code {
			t.Fatalf("issues: %+v", act.Issues)
		}
		if act.PR == nil || act.PR.Number != 9 {
			t.Fatalf("pr: %+v", act.PR)
		}
	}

	if rec := get("/api/threads/TH-99999999/activity"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown code: %d", rec.Code)
	}

	// A thread with no turns yet.
	rec := get("/api/threads/" + bot.ID + "/activity")
	var botAct protocol.ThreadActivity
	_ = json.Unmarshal(rec.Body.Bytes(), &botAct)
	if rec.Code != http.StatusOK || botAct.Role != "bot" || botAct.Turn != nil || botAct.TurnCount != 0 {
		t.Fatalf("empty thread: %d %+v", rec.Code, botAct)
	}
}

func TestRelatedThreadsEndpoint(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	suffix := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:4])
	proj, err := store.CreateProject(ctx, protocol.Project{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Name: "Related Test " + suffix, Cwd: t.TempDir(), IssuePrefix: "R" + suffix,
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteProject(context.Background(), proj.ID) })

	branch := "feat/related-" + strings.ToLower(suffix)
	mk := func(title string, mod func(*protocol.Thread)) protocol.Thread {
		t.Helper()
		th := protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, TargetID: db.DefaultLocalTargetID,
			Title: title, Harness: protocol.HarnessClaudeCode}
		if mod != nil {
			mod(&th)
		}
		created, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatalf("CreateThread %s: %v", title, err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), created.ID) })
		return created
	}
	bot := mk("Lead bot", func(th *protocol.Thread) { th.IsCaptain = true })
	self := mk("Self crew", func(th *protocol.Thread) { th.CaptainID = bot.ID; th.Branch = branch })
	fellow := mk("Fellow crew", func(th *protocol.Thread) { th.CaptainID = bot.ID; th.Branch = "feat/other-" + suffix })
	archived := mk("Archived crew", func(th *protocol.Thread) { th.CaptainID = bot.ID; th.Archived = true })
	sameIssue := mk("Reviewer", nil)
	parentOwner := mk("Parent owner", nil)
	childOwner := mk("Child owner", nil)
	sameBranch := mk("Branch twin", func(th *protocol.Thread) { th.Branch = branch })
	unrelated := mk("Unrelated", func(th *protocol.Thread) { th.Branch = "main" })
	_ = unrelated
	if archived.Archived != true {
		archived.Archived = true
		if _, err := store.UpdateThread(ctx, archived); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.UpdateThreadStatus(ctx, fellow.ID, protocol.ThreadStatusRunning); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateThreadStatus(ctx, childOwner.ID, protocol.ThreadStatusAwaitingQuestion); err != nil {
		t.Fatal(err)
	}

	issue := func(title, assigned, parent string) protocol.Issue {
		t.Helper()
		iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, ProjectID: proj.ID, CaptainID: bot.ID,
			Title: title, AssignedThreadID: assigned, ParentIssueID: parent})
		if err != nil {
			t.Fatalf("CreateIssue %s: %v", title, err)
		}
		t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
		return iss
	}
	parentIss := issue("Epic", parentOwner.ID, "")
	mine := issue("My piece", self.ID, parentIss.ID)
	child := issue("Sub piece", childOwner.ID, mine.ID)
	if _, err := store.AddIssueLink(ctx, protocol.IssueLink{IssueID: mine.ID, Kind: protocol.IssueLinkThread, ThreadID: sameIssue.ID}); err != nil {
		t.Fatal(err)
	}

	turn, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: fellow.ID, UserMessage: "go", Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	for i, b := range []protocol.ChatBlock{
		{Kind: protocol.BlockKindText, Content: "Running the suite."},
		{Kind: protocol.BlockKindToolCall, ToolName: "Bash", Status: "running", Input: map[string]any{"command": "go test ./..."}},
	} {
		b.ID, b.ThreadID, b.TurnID, b.Seq = uuid.NewString(), fellow.ID, turn.ID, int64(10+i)
		if _, err := store.UpsertBlock(ctx, b); err != nil {
			t.Fatal(err)
		}
	}

	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/api/threads/" + self.Code + "/related")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET related: %d %s", rec.Code, rec.Body)
	}
	var out protocol.RelatedThreads
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]protocol.RelatedThread{}
	var order []string
	for _, it := range out.Items {
		got[it.ThreadID] = it
		order = append(order, it.Title)
	}
	wantOrder := []string{"Fellow crew", "Child owner", "Lead bot", "Reviewer", "Parent owner", "Branch twin"}
	if strings.Join(order, "|") != strings.Join(wantOrder, "|") {
		t.Fatalf("order = %v, want %v", order, wantOrder)
	}
	if r := got[fellow.ID]; r.NowDoing != "Bash: go test ./..." || r.Relations[0] != "fellow crew" || r.Role != "crew" {
		t.Fatalf("fellow: %+v", r)
	}
	if r := got[bot.ID]; r.Relations[0] != "captain" || r.Role != "bot" {
		t.Fatalf("captain: %+v", r)
	}
	if r := got[sameIssue.ID]; r.Relations[0] != "same issue "+mine.Code {
		t.Fatalf("same issue: %+v", r)
	}
	if r := got[parentOwner.ID]; r.Relations[0] != "parent issue "+parentIss.Code || r.IssueCode != parentIss.Code {
		t.Fatalf("parent: %+v", r)
	}
	if r := got[childOwner.ID]; r.Relations[0] != "sub-issue "+child.Code || !r.NeedsYou {
		t.Fatalf("child: %+v", r)
	}
	if r := got[sameBranch.ID]; r.Relations[0] != "same branch" {
		t.Fatalf("branch: %+v", r)
	}
	if _, ok := got[archived.ID]; ok {
		t.Fatal("archived crew must be left out")
	}
	if _, ok := got[self.ID]; ok {
		t.Fatal("the thread itself must be left out")
	}

	// Limit keeps running threads and flags truncation.
	rec = get("/api/threads/" + self.ID + "/related?limit=2")
	out = protocol.RelatedThreads{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Items) != 2 || !out.Truncated || out.Items[0].ThreadID != fellow.ID {
		t.Fatalf("limit: %+v", out)
	}

	// A bot sees its crew.
	rec = get("/api/threads/" + bot.ID + "/related")
	out = protocol.RelatedThreads{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	crewSeen := 0
	for _, it := range out.Items {
		if len(it.Relations) > 0 && it.Relations[0] == "crew" {
			crewSeen++
		}
	}
	if crewSeen != 2 {
		t.Fatalf("bot related crew = %d: %+v", crewSeen, out.Items)
	}

	// The coordinator view needs no HTTP.
	srv := NewServer(Dependencies{Config: config.Load(), DB: store})
	items, err := srv.RelatedThreadsForTurn(ctx, self, 3)
	if err != nil || len(items) != 3 || items[0].NowDoing != "" {
		t.Fatalf("RelatedThreadsForTurn: %v %+v", err, items)
	}
}

func TestNowDoingLine(t *testing.T) {
	nd := db.ThreadNowDoing{Text: "Tests pass.", TextSeq: 5, ToolName: "Bash", Input: map[string]any{"command": "go test"}, ToolSeq: 9}
	if got := nowDoingLine(nd, true); got != "Bash: go test" {
		t.Fatalf("running newer tool: %q", got)
	}
	if got := nowDoingLine(nd, false); got != "Tests pass." {
		t.Fatalf("idle prefers text: %q", got)
	}
	nd.ToolSeq = 2
	if got := nowDoingLine(nd, true); got != "Tests pass." {
		t.Fatalf("older tool: %q", got)
	}
	if got := nowDoingLine(db.ThreadNowDoing{ToolName: "Read", Input: map[string]any{"file_path": "/a/b.go"}}, false); got != "Read: b.go" {
		t.Fatalf("tool only: %q", got)
	}
}

func TestWithPartialInput(t *testing.T) {
	// A call still being written: only the streamed head of its JSON input, cut mid-string.
	cut := withPartialInput(map[string]any{}, `{"command": "go test ./internal/api -run TestX && echo \"done`)
	if got := activityStepSummary("Bash", cut, nil); got != `Bash: go test ./internal/api -run TestX && echo "done` {
		t.Fatalf("cut partial: %q", got)
	}
	whole := withPartialInput(nil, `{"file_path": "/repo/a/b.go", "content": "x"}`)
	if got := activityStepSummary("Write", whole, nil); got != "Write: b.go" {
		t.Fatalf("complete partial: %q", got)
	}
	// A parsed input wins over the partial.
	in := map[string]any{"command": "ls"}
	if got := withPartialInput(in, `{"command": "rm -rf /"}`); got["command"] != "ls" {
		t.Fatalf("parsed input must win: %v", got)
	}
	if got := withPartialInput(in, ""); got["command"] != "ls" {
		t.Fatalf("no partial: %v", got)
	}
}
