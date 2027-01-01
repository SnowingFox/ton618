package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type crewDispatch struct {
	t             *testing.T
	store         *db.DB
	captain, crew protocol.Thread
	runner        *requestRunner
	coord         *turn.Coordinator
	router        http.Handler
}

func newCrewDispatch(t *testing.T) *crewDispatch {
	t.Helper()
	ctx, base := t.Context(), t.TempDir()
	store := openAPITestDB(t)
	thread := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.WorkspaceID, th.TargetID, th.Cwd = db.DefaultWorkspaceID, db.DefaultLocalTargetID, base
		th.CreatedByUserID, th.Harness, th.TitleSource = db.DefaultUserID, protocol.HarnessClaudeCode, "user"
		th.Title += " " + uuid.NewString()[:6]
		out, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), out.ID) })
		return out
	}
	captain := thread(protocol.Thread{Title: "Lead", IsCaptain: true, BotHome: filepath.Join(base, "home")})
	crew := thread(protocol.Thread{Title: "Checker", CaptainID: captain.ID})
	runner := &requestRunner{heldTurnRunner: heldTurnRunner{release: make(chan struct{}, 1)}, got: make(chan harness.TurnRequest, 8)}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetCrewWakeDebounce(time.Hour) // flush after the turn has ended
	t.Cleanup(func() {
		close(runner.release)
		shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shut)
	})
	router := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Coordinator: coord, NodeHub: hub,
		Auth: fakeResolver{tokens: map[string]auth.Principal{
			"ton_tt_lead": {Kind: auth.PrincipalTurn, WorkspaceID: captain.WorkspaceID, ThreadID: captain.ID, UserID: db.DefaultUserID, TurnID: "brief"},
			"person":      {Kind: auth.PrincipalLocalOwner, WorkspaceID: captain.WorkspaceID, UserID: db.DefaultUserID},
		}},
	}).Router()
	return &crewDispatch{t, store, captain, crew, runner, coord, router}
}

func (f *crewDispatch) issue(title string, status protocol.IssueStatus) protocol.Issue {
	f.t.Helper()
	iss, err := f.store.CreateIssue(f.t.Context(), protocol.Issue{WorkspaceID: f.crew.WorkspaceID, CaptainID: f.captain.ID, AssignedThreadID: f.crew.ID, Title: title, Status: status})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = f.store.DeleteIssue(context.Background(), iss.WorkspaceID, iss.ID) })
	return iss
}

func (f *crewDispatch) step(key string, iss protocol.Issue) string {
	f.t.Helper()
	flow, err := f.store.CreateFlow(f.t.Context(), db.NewFlow{WorkspaceID: f.crew.WorkspaceID, CaptainID: f.captain.ID, Title: key, Steps: []db.FlowStepInput{{Key: key, Title: key, ThreadID: f.crew.ID, IssueID: iss.ID}}})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = f.store.DeleteFlow(context.Background(), flow.ID) })
	return flow.Code
}

func dispatchIssue(ref string) protocol.TurnAttachment {
	return protocol.TurnAttachment{ID: "dispatch-issue", Kind: "issue", Name: ref, Ref: ref}
}

func (f *crewDispatch) tell(message string, atts ...protocol.TurnAttachment) *httptest.ResponseRecorder {
	return f.post("/api/threads/"+f.crew.ID+"/messages", map[string]any{"message": message, "attachments": atts})
}

func (f *crewDispatch) post(path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer ton_tt_lead")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f *crewDispatch) next(th protocol.Thread) harness.TurnRequest {
	f.t.Helper()
	select {
	case req := <-f.runner.got:
		if req.ThreadID != th.ID {
			f.t.Fatalf("expected a turn on %s, got %s", th.Code, req.ThreadID)
		}
		return req
	case <-time.After(5 * time.Second):
		f.t.Fatalf("no turn on %s", th.Code)
		return harness.TurnRequest{}
	}
}

func (f *crewDispatch) finish(th protocol.Thread) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(f.t.Context(), 5*time.Second)
	defer cancel()
	f.runner.release <- struct{}{}
	if err := f.coord.WaitAllIdle(ctx); err != nil {
		f.t.Fatal(err)
	}
	if th.ID == f.crew.ID {
		f.coord.FlushPendingCrewWakes()
	}
}

func (f *crewDispatch) checkLaunch(req harness.TurnRequest, issue, flow, step string) {
	f.t.Helper()
	for k, want := range map[string]string{"TON618_ISSUE_CODE": issue, "TON618_FLOW_CODE": flow, "TON618_FLOW_STEP": step} {
		if got := req.ExtraEnv[k]; got != want {
			f.t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if issue != "" && !strings.Contains(req.SystemInstructions, turn.CrewIssueWorkflow(issue)) || issue == "" && strings.Contains(req.SystemInstructions, "is your native ton618 issue") {
		f.t.Errorf("wrong primary issue in brief, want %q", issue)
	}
	if flow != "" && !strings.Contains(req.SystemInstructions, "ton flows step note "+flow+" "+step+" ") || flow == "" && strings.Contains(req.SystemInstructions, "ton flows step note ") {
		f.t.Errorf("wrong flow in brief, want %q / %q", flow, step)
	}
}

func (f *crewDispatch) checkUpdate(req harness.TurnRequest, iss protocol.Issue) {
	f.t.Helper()
	capReq := f.next(f.captain)
	rec, err := f.store.GetTurn(f.t.Context(), capReq.TurnID)
	if err != nil || rec.Source == nil || rec.Source.Kind != protocol.MessageSourceCrewUpdate || len(rec.Source.Items) != 1 {
		f.t.Fatalf("captain source = %+v, %v", rec.Source, err)
	}
	item := rec.Source.Items[0]
	if item.UpdateID != req.TurnID || item.IssueCode != iss.Code || item.IssueStatus != string(iss.Status) {
		f.t.Errorf("crew update for this turn = %s %s, want %s %s (right turn: %v)", item.IssueCode, item.IssueStatus, iss.Code, iss.Status, item.UpdateID == req.TurnID)
	}
	if !strings.Contains(capReq.Prompt, "[crew update]") || iss.Code != "" && !strings.Contains(capReq.Prompt, iss.Code+" "+string(iss.Status)) {
		f.t.Errorf("wrong captain prompt: %s", capReq.Prompt)
	}
	f.finish(f.captain)
}

func TestCrewTurnIssue(t *testing.T) {
	f := newCrewDispatch(t)
	a := f.issue("Check export", protocol.IssueStatusInProgress)
	b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	f.step("theme", b)
	export := f.step("export", a)
	rec := f.tell("Recheck", dispatchIssue(a.Code))
	if rec.Code != http.StatusCreated {
		t.Fatalf("tell: %d %s", rec.Code, rec.Body)
	}
	req := f.next(f.crew)
	f.checkLaunch(req, a.Code, export, "export")
	tr, err := f.store.GetTurn(t.Context(), req.TurnID)
	if err != nil || tr.Source == nil || tr.Source.IssueCode != a.Code || len(tr.Attachments) != 0 {
		t.Fatalf("expected the dispatch on the sender, not as a mention: %+v, %v", tr.Source, err)
	}
	if strings.Contains(req.SystemInstructions, "You are step `theme`") {
		t.Error("the brief also directed the crew to the unrelated step")
	}
	a.Status = protocol.IssueStatusInReview
	if _, err := f.store.UpdateIssue(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	f.finish(f.crew)
	f.checkUpdate(req, a)
}

func TestCrewTurnIssueDefaults(t *testing.T) {
	f := newCrewDispatch(t)
	start := func(message string, atts ...protocol.TurnAttachment) harness.TurnRequest {
		t.Helper()
		if rec := f.tell(message, atts...); rec.Code != http.StatusCreated {
			t.Fatalf("tell: %d %s", rec.Code, rec.Body)
		}
		return f.next(f.crew)
	}
	req := start("Hello")
	f.checkLaunch(req, "", "", "")
	f.finish(f.crew)
	f.checkUpdate(req, protocol.Issue{})

	bare := f.step("explore", protocol.Issue{})
	req = start("Explore")
	f.checkLaunch(req, "", bare, "explore")
	f.finish(f.crew)
	f.checkUpdate(req, protocol.Issue{})

	a := f.issue("Check export", protocol.IssueStatusInProgress)
	req = start("Continue")
	f.checkLaunch(req, a.Code, bare, "explore")
	f.finish(f.crew)
	f.checkUpdate(req, a)

	export := f.step("export", a)
	req = start("Go")
	f.checkLaunch(req, a.Code, export, "export")
	b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	f.step("theme", b)
	f.finish(f.crew)
	f.checkUpdate(req, a) // B appeared after this turn started.

	// Neither plain text, a typed mention nor an ordinary attachment is a dispatch.
	mention := protocol.TurnAttachment{ID: "issue:" + a.ID, Kind: "issue", Name: a.Title, Ref: a.Code}
	req = start("Compare "+a.Code+" to @issue:"+b.Code, mention)
	f.checkLaunch(req, "", "", "")
	tr, err := f.store.GetTurn(t.Context(), req.TurnID)
	if err != nil || len(tr.Attachments) != 2 || tr.Attachments[0].ID != mention.ID || tr.Attachments[1].Token == "" {
		t.Fatalf("the attachment and typed mention must both remain context: %+v, %v", tr.Attachments, err)
	}
	f.finish(f.crew)
	f.checkUpdate(req, protocol.Issue{})

	f.step("verify", a)
	req = start("Recheck", dispatchIssue(a.ID))
	f.checkLaunch(req, a.Code, "", "") // two possible steps for A
	f.finish(f.crew)
	f.checkUpdate(req, a)
}

func TestCrewTurnIssueQueue(t *testing.T) {
	f := newCrewDispatch(t)
	a := f.issue("Check export", protocol.IssueStatusInProgress)
	b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	export, theme := f.step("export", a), f.step("theme", b)
	if rec := f.tell("Recheck", dispatchIssue(a.Code)); rec.Code != http.StatusCreated {
		t.Fatalf("tell: %d %s", rec.Code, rec.Body)
	}
	first := f.next(f.crew)
	f.checkLaunch(first, a.Code, export, "export")
	if rec := f.tell("One more detail"); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"steered":true`) {
		t.Fatalf("plain tell should still steer: %d %s", rec.Code, rec.Body)
	}
	// The ordinary message between two jobs must absorb neither of them.
	for _, atts := range [][]protocol.TurnAttachment{{dispatchIssue(b.Code)}, nil, {dispatchIssue(a.Code)}} {
		rec := f.tell("Check again", atts...)
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"queued":`) {
			t.Fatalf("message did not queue: %d %s", rec.Code, rec.Body)
		}
	}
	f.runner.release <- struct{}{}
	second := f.next(f.crew)
	f.checkLaunch(second, b.Code, theme, "theme")
	f.runner.release <- struct{}{}
	f.checkLaunch(f.next(f.crew), "", "", "")
	// The second queued dispatch loses its assignment while it waits.
	// It must not inherit B as the only assignment left.
	a.AssignedThreadID = ""
	if _, err := f.store.UpdateIssue(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	f.runner.release <- struct{}{}
	last := f.next(f.crew)
	f.checkLaunch(last, "", "", "")
	f.finish(f.crew)
	f.checkUpdate(last, protocol.Issue{})
}

func TestCrewTurnIssueCommentsAndAnswers(t *testing.T) {
	f := newCrewDispatch(t)
	a := f.issue("Check export", protocol.IssueStatusInProgress)
	b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	export := f.step("export", a)
	if err := f.coord.NotifyIssueComment(t.Context(), f.crew.ID, a, protocol.IssueComment{AuthorKind: string(protocol.IssueActorUser), Body: "Check again"}, db.DefaultUserID); err != nil {
		t.Fatal(err)
	}
	req := f.next(f.crew)
	f.checkLaunch(req, a.Code, export, "export")
	f.finish(f.crew)
	f.checkUpdate(req, a)
	for _, answers := range [][]turn.ResolvedIssueAsk{{{Issue: a}}, {{Issue: a}, {Issue: b}}} {
		if err := f.coord.NotifyIssueAskAnswers(t.Context(), f.crew.ID, answers, "Reviewer", db.DefaultUserID); err != nil {
			t.Fatal(err)
		}
		req = f.next(f.crew)
		if len(answers) == 1 {
			f.checkLaunch(req, a.Code, export, "export")
			f.finish(f.crew)
			f.checkUpdate(req, a)
		} else {
			f.checkLaunch(req, "", "", "")
			f.finish(f.crew)
			f.checkUpdate(req, protocol.Issue{})
		}
	}
}

func TestCrewTurnIssueRequiresAssignment(t *testing.T) {
	f := newCrewDispatch(t)
	a := f.issue("Already linked", protocol.IssueStatusInProgress)
	b := f.issue("Assigned", protocol.IssueStatusTodo)
	a.AssignedThreadID = ""
	if _, err := f.store.UpdateIssue(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if rec := f.tell("Recheck", dispatchIssue(a.Code)); rec.Code != http.StatusBadRequest {
		t.Fatalf("a link isn't an assignment: %d %s", rec.Code, rec.Body)
	}
	if rec := f.tell("Recheck", dispatchIssue(b.Code), dispatchIssue(a.Code)); rec.Code != http.StatusBadRequest {
		t.Fatalf("conflicting references: %d %s", rec.Code, rec.Body)
	}
	if rec := f.tell("Recheck", dispatchIssue("EX-99999")); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown issue: %d %s", rec.Code, rec.Body)
	}
	// Once released to its owner, the thread is read-only for the captain.
	released := f.crew
	released.CaptainID = ""
	if _, err := f.store.UpdateThread(t.Context(), released); err != nil {
		t.Fatal(err)
	}
	if rec := f.tell("Recheck", dispatchIssue(b.Code)); rec.Code != http.StatusForbidden || codeOf(rec) != errCodePersonThread {
		t.Fatalf("person's thread: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.store.UpdateThread(t.Context(), f.crew); err != nil {
		t.Fatal(err)
	}
	// A captain with a narrower audience must not send issue context to a public crew.
	f.captain.Visibility = "private"
	if _, err := f.store.UpdateThread(t.Context(), f.captain); err != nil {
		t.Fatal(err)
	}
	if rec := f.tell("Recheck", dispatchIssue(b.Code)); rec.Code != http.StatusForbidden {
		t.Fatalf("private captain: %d %s", rec.Code, rec.Body)
	}
	if turns, err := f.store.ListTurns(t.Context(), f.crew.ID); err != nil || len(turns) != 0 {
		t.Fatalf("rejected dispatch created a turn: %d, %v", len(turns), err)
	}
}

func TestCrewTurnIssueCannotJoinAnotherTurnAsANote(t *testing.T) {
	f := newCrewDispatch(t)
	a := f.issue("Check export", protocol.IssueStatusInProgress)
	f.coord.SetRouteNeedsPerson(func(context.Context, string, string, string, string) bool { return true })
	if rec := f.tell("Recheck", dispatchIssue(a.Code)); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "needs_person") {
		t.Fatalf("a dispatch needs its own turn and a permitted cause: %d %s", rec.Code, rec.Body)
	}
}

func TestCrewTurnIssueHiddenFromSender(t *testing.T) {
	f := newSharingFixture(t)
	lead, crew := f.thread("workspace", true), f.thread("workspace", false)
	crew.CaptainID = lead.ID
	if _, err := f.store.UpdateThread(t.Context(), crew); err != nil {
		t.Fatal(err)
	}
	other, err := f.store.CreateThread(t.Context(), protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: lead.TargetID, CreatedByUserID: f.viewer.ID,
		Title: "Private lead", IsCaptain: true, Visibility: "private", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	hidden, err := f.store.CreateIssue(t.Context(), protocol.Issue{
		WorkspaceID: f.teamWS.ID, CaptainID: other.ID, AssignedThreadID: crew.ID, Title: "Private task",
	})
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.authn.IssueTurnTokenForUser(t.Context(), f.teamWS.ID, f.creator.ID, lead.ID, "dispatch", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec := f.do(token, f.teamWS.ID, http.MethodPost, "/api/threads/"+crew.ID+"/messages", map[string]any{
		"message": "Check", "attachments": []protocol.TurnAttachment{dispatchIssue(hidden.Code)},
	})
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "issue not found") {
		t.Fatalf("hidden issue: %d %s", rec.Code, rec.Body)
	}
}

func TestCrewTurnIssueRetry(t *testing.T) {
	f := newCrewDispatch(t)
	a := f.issue("Check export", protocol.IssueStatusInProgress)
	export := f.step("export", a)
	failed, err := f.store.CreateTurn(t.Context(), protocol.TurnRecord{
		ThreadID: f.crew.ID, UserID: db.DefaultUserID, Status: protocol.TurnStatusFailed, UserMessage: "Check",
	})
	if err != nil {
		t.Fatal(err)
	}
	b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	f.step("theme", b)
	if _, err := f.coord.RetryLastTurn(t.Context(), f.crew.ID, failed.ID, turn.StartTurnInput{UserID: db.DefaultUserID}, true); err != nil {
		t.Fatal(err)
	}
	req := f.next(f.crew)
	f.checkLaunch(req, a.Code, export, "export")
	f.finish(f.crew)
	f.checkUpdate(req, a)
}

// A top-up starts what waited, on credits. A retry sent as an edit has
// already replaced the failed turn by the time the queue can run.
func TestCrewTurnIssueCreditPause(t *testing.T) {
	for _, tc := range []struct {
		name            string
		retry, assigned bool
	}{
		{"dispatch", false, true},
		{"retry", true, true},
		{"retry without an assignment", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCrewDispatch(t)
			ctx := t.Context()
			var a protocol.Issue
			var flow, step string
			if tc.assigned {
				a = f.issue("Check export", protocol.IssueStatusInProgress)
				flow, step = f.step("export", a), "export"
			}
			f.coord.SetWorkPause(func(context.Context, turn.PausedWork) (*protocol.WorkPause, bool, error) {
				return &protocol.WorkPause{Code: "out_of_credits"}, false, nil
			})
			if tc.retry {
				old, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
					ThreadID: f.crew.ID, UserID: db.DefaultUserID, Status: protocol.TurnStatusFailed, UserMessage: "Check",
				})
				if err != nil {
					t.Fatal(err)
				}
				if tr, err := f.coord.EditTurn(ctx, f.crew.ID, old.ID, old.UserMessage, turn.StartTurnInput{UserID: db.DefaultUserID}); err != nil || tr.ID != "" {
					t.Fatalf("retry: %s, %v", tr.ID, err)
				}
			} else if rec := f.tell("Recheck", dispatchIssue(a.Code)); rec.Code != http.StatusAccepted {
				t.Fatalf("dispatch: %d %s", rec.Code, rec.Body)
			}
			if q := f.coord.QueuedMessages(ctx, f.crew.ID); len(q) != 1 || q[0].Paused == nil || q[0].Paused.Code != "out_of_credits" {
				t.Fatalf("expected a paused message: %+v", q)
			}
			b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
			f.step("theme", b)
			f.coord.SetWorkPause(func(context.Context, turn.PausedWork) (*protocol.WorkPause, bool, error) {
				return nil, true, nil
			})
			f.coord.DrainThreadQueue(ctx, f.crew.ID)
			req := f.next(f.crew)
			var paid bool
			var id string
			err := f.store.Pool().QueryRow(ctx, "SELECT on_credits, COALESCE(crew_issue_id, '') FROM turns WHERE id = $1", req.TurnID).Scan(&paid, &id)
			if err != nil || !paid || id != a.ID {
				t.Errorf("on credits: %t, issue %q, want %q, %v", paid, id, a.ID, err)
			}
			f.checkLaunch(req, a.Code, flow, step)
			f.finish(f.crew)
			f.checkUpdate(req, a)
		})
	}
}

// A captain can name the job in the crew's first brief, before the new
// thread can run. More assignments can arrive while that brief waits.
func TestCrewTurnIssueFirstBrief(t *testing.T) {
	for _, name := range []string{"another assignment", "original reassigned"} {
		t.Run(name, func(t *testing.T) {
			f := newCrewDispatch(t)
			ctx := t.Context()
			if _, err := f.coord.HoldTurns(ctx, "test", 1); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = f.store.EndTurnHold(context.Background(), "test") })
			a := f.issue("Check export", protocol.IssueStatusInProgress)
			previous := f.crew.ID
			f.crew = f.createWithWaitingBrief(a)
			b := f.issue("Pick theme", protocol.IssueStatusNeedsYou)
			f.step("theme", b)
			flow, step := f.step("export", a), "export"
			want := a
			if name == "original reassigned" {
				a.AssignedThreadID = previous
				if _, err := f.store.UpdateIssue(ctx, a); err != nil {
					t.Fatal(err)
				}
				want, flow, step = protocol.Issue{}, "", ""
			}
			if _, err := f.coord.ResumeTurns(ctx, "test"); err != nil {
				t.Fatal(err)
			}
			f.coord.DrainThreadQueue(ctx, f.crew.ID)
			req := f.next(f.crew)
			f.checkLaunch(req, want.Code, flow, step)
			f.finish(f.crew)
			f.checkUpdate(req, want)
		})
	}
}

func (f *crewDispatch) createWithWaitingBrief(a protocol.Issue) protocol.Thread {
	f.t.Helper()
	rec := f.post("/api/threads", map[string]string{
		"captainId": f.captain.ID, "cwd": f.captain.Cwd, "title": "New crew",
		"issueId": a.ID, "initialMessage": "Recheck",
	})
	var made createdWithMessage
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &made) != nil ||
		made.FirstMessage == nil || !made.FirstMessage.Stored || made.FirstMessage.Waits == "" {
		f.t.Fatalf("create with waiting brief: %d %s", rec.Code, rec.Body)
	}
	f.t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), made.ID) })
	return made.Thread
}

func TestCrewTurnIssueFirstBriefWaitsForPerson(t *testing.T) {
	f := newCrewDispatch(t)
	ctx := t.Context()
	a := f.issue("Check export", protocol.IssueStatusTodo)
	f.coord.SetRouteNeedsPerson(func(context.Context, string, string, string, string) bool { return true })
	f.crew = f.createWithWaitingBrief(a)
	if turns, err := f.store.ListTurns(ctx, f.crew.ID); err != nil || len(turns) != 0 {
		t.Fatalf("unconfirmed brief started a turn: %d, %v", len(turns), err)
	}
	if notes, err := f.store.WaitingNotes(ctx, f.crew.ID, db.DefaultUserID); err != nil || len(notes) != 1 {
		t.Fatalf("expected one waiting brief: %+v, %v", notes, err)
	}
	// The person reads the note. The note still names A, but does not select
	// an assignment for the person's own turn.
	f.issue("Pick theme", protocol.IssueStatusNeedsYou)
	in := turn.StartTurnInput{Message: "Read what is waiting.", UserID: db.DefaultUserID, Intent: protocol.TurnIntentReadWaiting}
	cause := protocol.Cause{By: db.DefaultUserID, Via: protocol.SignInWeb, Directly: true}
	if _, err := f.coord.SendOrSteer(ctx, f.crew.ID, in.CausedAs(cause)); err != nil {
		t.Fatal(err)
	}
	req := f.next(f.crew)
	f.checkLaunch(req, "", "", "")
	if !strings.Contains(req.Prompt, turn.UnconfirmedNote) {
		t.Fatal("the waiting brief was not read")
	}
	f.finish(f.crew)
	added, err := f.store.AddedMessages(ctx, f.crew.ID, req.TurnID)
	if err != nil || len(added) != 1 || added[0].Source == nil || added[0].Source.IssueCode != a.Code {
		t.Fatalf("lost the note's assignment: %+v, %v", added, err)
	}
	f.checkUpdate(req, protocol.Issue{})
}

// Offline creation uses the same queue. A person creating crew for a
// captain has not sent a message as that captain.
func TestCrewTurnIssueFirstBriefOffline(t *testing.T) {
	f := newSharingFixture(t)
	lead := f.thread("private", true)
	lead.TargetID = f.offlineComputer()
	if _, err := f.store.UpdateThread(f.ctx, lead); err != nil {
		t.Fatal(err)
	}
	a, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.teamWS.ID, CaptainID: lead.ID, Title: "Check export"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, lead.ID, "brief", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]string{"targetId": lead.TargetID, "captainId": lead.ID, "issueId": a.ID, "initialMessage": "Check", "cwd": "/w/p"}
	if rec := f.do("", f.teamWS.ID, http.MethodPost, "/api/threads", body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous create: %d %s", rec.Code, rec.Body)
	}
	body["visibility"] = "workspace"
	if rec := f.do(token, f.teamWS.ID, http.MethodPost, "/api/threads", body); codeOf(rec) != "visibility_mismatch" {
		t.Fatalf("private captain: %d %s", rec.Code, rec.Body)
	}
	delete(body, "visibility")
	for _, sender := range []string{f.creatorTok, token} {
		rec := f.do(sender, f.teamWS.ID, http.MethodPost, "/api/threads", body)
		var made createdWithMessage
		if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &made) != nil || made.Visibility != "private" ||
			made.FirstMessage == nil || made.FirstMessage.Waits != "its computer is offline" {
			t.Fatalf("offline create: %d %s", rec.Code, rec.Body)
		}
		q, err := f.store.ListThreadQueuedMessages(f.ctx, made.ID)
		if err != nil || len(q) != 1 {
			t.Fatalf("offline queue: %+v, %v", q, err)
		}
		src := q[0].Source
		if sender == token {
			if src == nil || src.ThreadID != lead.ID || src.Relation != "captain" || src.IssueCode != a.Code {
				t.Fatalf("captain's brief: %+v", src)
			}
		} else if src != nil {
			t.Fatalf("person's message must have no source: %+v", src)
		}
	}
}
