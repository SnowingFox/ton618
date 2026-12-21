package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func privateRoom(t *testing.T, f *sharingFixture, members ...string) protocol.WorkstreamDetail {
	t.Helper()
	ws := f.teamWS.ID
	r := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{"name": "Roadmap", "runOn": "target", "targetId": "tgt-" + ws, "memberUserIds": members})
	if r.Code != 201 {
		t.Fatalf("create workstream: %d %s", r.Code, r.Body)
	}
	return decodeDetail(t, r.Body.Bytes())
}

func TestWorkstreamPrivateDescendants(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	create := func(parent string) protocol.Issue {
		t.Helper()
		r := f.do(f.creatorTok, ws, "POST", "/api/issues", map[string]string{"parentIssueId": parent, "title": "Milestone notes"})
		var issue protocol.Issue
		if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &issue) != nil {
			t.Fatalf("create: %d %s", r.Code, r.Body)
		}
		return issue
	}
	child := create(room.Issue.ID)
	if child.CaptainID != room.ID {
		t.Fatalf("parent-only child is missing private owner: %q", child.CaptainID)
	}
	grandchild := create(child.ID)
	moved := create("")
	patch := func(id string, body map[string]any, code int) {
		t.Helper()
		r := f.do(f.creatorTok, ws, "PATCH", "/api/issues/"+id, body)
		if r.Code != code {
			t.Fatalf("patch %v: %d %s", body, r.Code, r.Body)
		}
	}
	patch(moved.ID, map[string]any{"parentIssueId": room.Issue.Code}, 200)
	other := privateRoom(t, f)
	patch(child.ID, map[string]any{"captainId": nil, "parentIssueId": nil}, 409)
	patch(child.ID, map[string]any{"parentIssueId": other.Issue.ID}, 409)
	patch(child.ID, map[string]any{"assignedThreadId": other.ID}, 409)
	check := func(tok string) {
		t.Helper()
		for _, i := range []protocol.Issue{child, grandchild, moved} {
			for _, path := range []string{"/api/issues/" + i.Code, "/api/issues/" + i.ID + "/events"} {
				if r := f.do(tok, ws, "GET", path, nil); r.Code != 404 {
					t.Fatalf("read %s: %d %s", path, r.Code, r.Body)
				}
			}
			if r := f.do(tok, ws, "PATCH", "/api/issues/"+i.ID, map[string]string{"status": "done"}); r.Code != 404 {
				t.Fatalf("write: %d %s", r.Code, r.Body)
			}
		}
		for _, path := range []string{"/api/issues", "/api/issues?q=Milestone", "/api/issues?parentIssueId=" + room.Issue.ID} {
			r := f.do(tok, ws, "GET", path, nil)
			if strings.Contains(r.Body.String(), "Milestone") {
				t.Fatalf("leak in %s", path)
			}
		}
	}
	check(f.viewerTok)
	if r := f.do(f.editorTok, ws, "GET", "/api/issues/"+child.ID, nil); r.Code != 200 {
		t.Fatal(r.Body)
	}
	if r := f.do(f.editorTok, ws, "DELETE", "/api/workstreams/"+room.ID+"/members/me", nil); r.Code != 204 {
		t.Fatal(r.Body)
	}
	check(f.editorTok)
	if ev, ok := f.srv.issueEvent(f.ctx, "issue.created", child.ID, &child, nil); !ok || len(ev.OnlyUserIDs) != 1 || ev.OnlyUserIDs[0] != f.creator.ID {
		t.Fatal("wrong child audience")
	}
	if err := f.store.DeleteThread(f.ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	check(f.creatorTok)
}

func TestWorkstreamPrivateMentions(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	child, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: ws, Title: "Private milestone", ParentIssueID: room.Issue.ID})
	if err != nil {
		t.Fatal(err)
	}
	check := func(viewer string, n int) {
		t.Helper()
		got := turn.ResolveTypedMentions(f.ctx, f.store, ws, viewer, "@issue:"+room.Issue.Code+" @issue:"+child.Code, nil)
		if len(got) != n {
			t.Fatalf("expected %d resolved mentions, got %+v", n, got)
		}
	}
	check(f.creator.ID, 2)
	check(f.editor.ID, 2)
	check(f.viewer.ID, 0)
	check("", 0)
	if r := f.do(f.editorTok, ws, "DELETE", "/api/workstreams/"+room.ID+"/members/me", nil); r.Code != 204 {
		t.Fatal(r.Body)
	}
	check(f.editor.ID, 0)
}

func TestWorkstreamPrivateImports(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	gh := protocol.Issue{WorkspaceID: ws, Title: "Private notes", GitHubIssueURL: "https://github.com/example/atlas/issues/42", ParentIssueID: room.Issue.ID, CaptainID: room.ID}
	child, err := f.store.CreateIssue(f.ctx, gh)
	if err != nil {
		t.Fatal(err)
	}
	gh.ParentIssueID, gh.CaptainID, gh.Title = "", "", "Changed"
	denied := func(viewer string) {
		t.Helper()
		got, err := f.store.UpsertGitHubIssue(db.WithIssueViewer(f.ctx, viewer, ""), gh)
		if !errors.Is(err, db.ErrNotFound) || got.ID != "" {
			t.Errorf("import returned private issue: %q %v", got.ID, err)
		}
	}
	denied(f.viewer.ID)
	if got, err := f.store.GetIssue(f.ctx, ws, child.ID); err != nil || got.Title != child.Title {
		t.Errorf("hidden match was modified: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		denied(f.viewer.ID)
	}()
	got, err := f.store.UpsertGitHubIssue(db.WithIssueViewer(f.ctx, f.editor.ID, ""), gh)
	<-done
	if err != nil || got.ID != child.ID || got.CaptainID != room.ID {
		t.Fatalf("authorized reimport: %+v %v", got, err)
	}
	if err := f.store.DeleteThread(f.ctx, room.ID); err != nil {
		t.Fatal(err)
	}
	denied(f.viewer.ID)
	denied(f.creator.ID)
}

func TestWorkstreamPolicyReadFailure(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	// Infinity is a valid database timestamp but cannot be decoded into
	// time.Time. Policy loading fails while the foreign key and writes work.
	if _, err := f.store.Pool().Exec(f.ctx, "UPDATE workspaces SET created_at='infinity' WHERE id=$1", ws); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.GetWorkspace(f.ctx, ws); err == nil {
		t.Fatal("expected policy read failure")
	}
	r := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]string{"name": "Private planning", "runOn": "target", "targetId": "tgt-" + ws})
	if r.Code != 500 {
		t.Fatalf("unexpected response: %d %s", r.Code, r.Body)
	}
	issues, err := f.store.ListIssues(f.ctx, db.IssueFilter{WorkspaceID: ws})
	if err != nil || len(issues) != 0 {
		t.Fatalf("created tracker despite unreadable policy: %v %v", issues, err)
	}
	if _, err := f.store.Pool().Exec(f.ctx, "UPDATE workspaces SET created_at=now() WHERE id=$1", ws); err != nil {
		t.Fatal(err)
	}
	if got := privateRoom(t, f); got.Visibility != "private" {
		t.Fatalf("retry visibility: %s", got.Visibility)
	}
}

func TestWorkstreamOwnerlessPrivate(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	legacy, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, Visibility: "private", Title: "Legacy", IsCaptain: true, CaptainKind: "workstream"})
	if err != nil {
		t.Fatal(err)
	}
	if r := f.do(f.creatorTok, ws, "POST", "/api/issues", map[string]string{"title": "Private child", "parentIssueId": room.Issue.ID}); r.Code != 201 {
		t.Fatalf("create child: %d %s", r.Code, r.Body)
	}
	assertPromptCount := func(want int) {
		t.Helper()
		items, err := f.srv.listOpenIssuesForBot(f.ctx, ws, "", room.ID)
		if err != nil || len(items) != want {
			t.Errorf("captain prompt returned %d issues, want %d: %v", len(items), want, err)
		}
	}
	assertPromptCount(2)
	token, err := f.authn.IssueTurnTokenForUser(f.ctx, ws, f.editor.ID, room.ID, "turn-"+randomHex(4), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if r := f.do(token, ws, "GET", "/api/issues/"+room.Issue.ID, nil); r.Code != 200 {
		t.Fatalf("active turn before owner removal: %d %s", r.Code, r.Body)
	}
	if _, err := f.store.Pool().Exec(f.ctx, "DELETE FROM users WHERE id=$1", f.creator.ID); err != nil {
		t.Fatal(err)
	}
	assertPromptCount(0)
	if code, err := f.store.WorkstreamIssueCode(f.ctx, ws, room.ID); !errors.Is(err, db.ErrNotFound) || code != "" {
		t.Errorf("ownerless tracker in turn preamble: %s %v", code, err)
	}
	for _, method := range []string{"GET", "PATCH"} {
		if r := f.do(token, ws, method, "/api/issues/"+room.Issue.ID, map[string]string{"title": "Turn edit"}); r.Code != 404 && r.Code != 403 {
			t.Errorf("ownerless tracker accessible to stale turn on %s: %d", method, r.Code)
		}
	}
	for _, tok := range []string{f.viewerTok, f.adminTok, f.editorTok} {
		for _, path := range []string{"/api/workstreams/" + room.ID, "/api/issues/" + room.Issue.Code, "/api/issues/" + room.Issue.ID + "/events"} {
			if r := f.do(tok, ws, "GET", path, nil); r.Code != 404 {
				t.Errorf("visible ownerless record %s: %d", path, r.Code)
			}
		}
		if r := f.do(tok, ws, "PATCH", "/api/issues/"+room.Issue.ID, map[string]string{"title": "Edited"}); r.Code != 404 {
			t.Errorf("editable ownerless record: %d", r.Code)
		}
		for _, path := range []string{"/api/issues", "/api/workstreams"} {
			if r := f.do(tok, ws, "GET", path, nil); r.Code != 200 || strings.Contains(r.Body.String(), room.Issue.ID) {
				t.Errorf("ownerless issue visible in %s: %d", path, r.Code)
			}
		}
	}
	if got, err := f.store.BackfillWorkstreamIssue(f.ctx, legacy.ID); err != nil || got != nil {
		t.Errorf("backfilled ownerless private room: %v %v", got, err)
	}
}

func TestWorkstreamConcurrentLeaves(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID, f.viewer.ID)
	crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, Visibility: "private", Title: "Archived crew", Archived: true, CaptainID: room.ID, CreatedByUserID: f.editor.ID, EditorUserIDs: []string{f.viewer.ID, f.creator.ID}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 2)
	start := make(chan struct{})
	for _, tok := range []string{f.viewerTok, f.editorTok} {
		go func() { <-start; done <- f.do(tok, ws, "DELETE", "/api/workstreams/"+room.ID+"/members/me", nil).Code }()
	}
	close(start)
	for range 2 {
		if code := <-done; code != 204 {
			t.Errorf("leave status %d", code)
		}
	}
	if _, _, err := f.store.ChangeWorkstreamMembers(f.ctx, room.Thread, []string{f.viewer.ID}, ""); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("accepted stale owner replacement: %v", err)
	}
	archived, err := f.store.GetThread(f.ctx, crew.ID)
	if err != nil || !archived.Archived {
		t.Fatalf("archived: %v", err)
	}
	archived.Archived = false
	if _, err := f.store.UpdateThread(f.ctx, archived); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{room.ID, crew.ID} {
		th, err := f.store.GetThread(f.ctx, id)
		if err != nil || th.CreatedByUserID != f.creator.ID || len(th.EditorUserIDs) != 0 {
			t.Errorf("stale audience %s: %v %v", id, protocol.ThreadAudience(th), err)
		}
	}
	for _, tok := range []string{f.viewerTok, f.editorTok} {
		for _, path := range []string{"/api/issues/" + room.Issue.Code, "/api/threads/" + crew.ID} {
			if r := f.do(tok, ws, "GET", path, nil); r.Code != 404 {
				t.Errorf("access after leaving: %s %d", path, r.Code)
			}
		}
	}
	issue, err := f.store.GetIssue(f.ctx, ws, room.Issue.ID)
	ev, ok := f.srv.issueEvent(f.ctx, "issue.updated", issue.ID, &issue, nil)
	if err != nil || !ok || len(ev.OnlyUserIDs) != 1 || ev.OnlyUserIDs[0] != f.creator.ID {
		t.Errorf("event audience: %v", ev.OnlyUserIDs)
	}
}

func TestWorkstreamPersonalWindow(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	room := privateRoom(t, f, f.editor.ID)
	if _, err := f.store.Pool().Exec(f.ctx, `INSERT INTO issues(id,workspace_id,code,number,title) SELECT $1||'-'||n,$1,'TEST-'||n,n,'Newer issue' FROM generate_series(1,310) n`, ws); err != nil {
		t.Fatal(err)
	}
	check := func(tok string, n int) {
		t.Helper()
		r := f.do(tok, ws, "GET", "/api/issues?ownedWorkstreams=true&limit=500", nil)
		var issues []protocol.Issue
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &issues) != nil || len(issues) != n || (n > 0 && issues[0].ID != room.Issue.ID) {
			t.Errorf("wanted %d personal trackers, got status %d with %d rows", n, r.Code, len(issues))
		}
	}
	check(f.creatorTok, 1)
	check(f.editorTok, 0)
	for _, archived := range []bool{true, false} {
		th, err := f.store.GetThread(f.ctx, room.ID)
		if err != nil {
			t.Fatal(err)
		}
		th.Archived = archived
		if _, err = f.store.UpdateThread(f.ctx, th); err != nil {
			t.Fatal(err)
		}
		if archived {
			check(f.creatorTok, 0)
		} else {
			check(f.creatorTok, 1)
		}
	}
}
