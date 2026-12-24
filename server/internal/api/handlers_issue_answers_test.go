package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// issueAnswersFixture is a workspace whose captain (owned by alice, edited by bea) has a crew thread
// that carl edits. dora is a member who can only read.
type issueAnswersFixture struct {
	t                                *testing.T
	store                            *db.DB
	h                                http.Handler
	ws                               string
	calls                            chan commentWake
	captain, crew                    protocol.Thread
	alice, bea, carl, dora, stranger string
	captainTurn, crewTurn, readKey   string
	project                          string
}

func newIssueAnswersFixture(t *testing.T) *issueAnswersFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	isolatedGit(t, base, "init", "-q")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	f := &issueAnswersFixture{t: t, store: store, calls: make(chan commentWake, 32)}
	var users, spaces []string
	person := func(name string) (string, string) {
		email := strings.ToLower(name) + "-answers-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email})
		must(err)
		users, spaces = append(users, u.ID), append(spaces, ws.ID)
		return u.ID, ws.ID
	}
	alice, ws := person("Alice")
	bea, _ := person("Bea")
	carl, _ := person("Carl")
	dora, _ := person("Dora")
	stranger, strangerWS := person("Sam")
	f.ws = ws
	for _, id := range []string{bea, carl, dora} {
		must(store.AddWorkspaceMember(ctx, ws, id, "member"))
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = ANY($1)`, spaces)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, users)
	})

	nodeID := "node-answers-" + randomHex(3)
	_, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: ws, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline})
	must(err)
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-answers-" + randomHex(3), WorkspaceID: ws, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: base})
	must(err)
	proj, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: ws, Name: "Answers " + randomHex(3), TargetID: tgt.ID, Cwd: base, IssuePrefix: "A" + strings.ToUpper(randomHex(2))})
	must(err)
	f.project = proj.ID
	thread := func(th protocol.Thread) protocol.Thread {
		th.WorkspaceID, th.TargetID, th.ProjectID, th.Cwd = ws, tgt.ID, proj.ID, base
		th.Harness, th.CreatedByUserID, th.Visibility, th.RouteID, th.TitleSource = protocol.HarnessCodex, alice, "workspace", "subscription:codex", "user"
		out, err := store.CreateThread(ctx, th)
		must(err)
		return out
	}
	f.captain = thread(protocol.Thread{Title: "Atlas", IsCaptain: true, BotHome: filepath.Join(base, "bot-home"), EditorUserIDs: []string{bea}})
	f.crew = thread(protocol.Thread{Title: "Storage crew", CaptainID: f.captain.ID, EditorUserIDs: []string{carl}})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	mem := kv.NewMemory()
	authSvc := auth.NewService(store, mem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	hub := node.NewNodeHub(ws, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, ws, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&commentWakeRunner{calls: f.calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetCaptainConfig("http://fixture.invalid", nil)
	coord.SetCrewWakeDebounce(10 * time.Second)
	coord.SetStrictNodeTenancy(true)
	coord.SetTurnTokenIssuer(authSvc)
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:codex"}}
	})
	coord.SetSubscriptionCredentials(&subscriptionsByUser{})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	f.h = NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: mem, NodeHub: hub, Coordinator: coord, RealtimeHub: realtime.NewHub(store)}).Router()

	session := func(ws, uid string) string {
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		must(err)
		return tok
	}
	f.alice, f.bea, f.carl, f.dora, f.stranger = session(ws, alice), session(ws, bea), session(ws, carl), session(ws, dora), session(strangerWS, stranger)
	key, err := authSvc.CreateAPIKey(ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: ws, UserID: alice, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}, auth.CreateAPIKeyInput{Name: "read", Scopes: []auth.Scope{auth.ScopeRead}})
	must(err)
	f.readKey = key.Secret
	f.captainTurn, err = authSvc.IssueTurnTokenForUser(ctx, ws, alice, f.captain.ID, "tu-cap", "", "", time.Hour)
	must(err)
	f.crewTurn, err = authSvc.IssueTurnTokenForUser(ctx, ws, alice, f.crew.ID, "tu-crew", "", "", time.Hour)
	must(err)
	return f
}

func (f *issueAnswersFixture) request(ctx context.Context, tok, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			f.t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

// ask creates an issue of the captain with a question from by ("" = the captain itself).
func (f *issueAnswersFixture) ask(title, question, by, assigned string, options ...string) protocol.Issue {
	f.t.Helper()
	iss, err := f.store.CreateIssue(context.Background(), protocol.Issue{WorkspaceID: f.ws, ProjectID: f.project, CaptainID: f.captain.ID, AssignedThreadID: assigned, Title: title, Status: protocol.IssueStatusInProgress})
	if err != nil {
		f.t.Fatal(err)
	}
	return f.askOn(iss.ID, question, by, options...)
}

func (f *issueAnswersFixture) askOn(issueID, question, by string, options ...string) protocol.Issue {
	f.t.Helper()
	in := db.CreateIssueAskInput{Question: question}
	for _, o := range options {
		in.Options = append(in.Options, protocol.IssueAskOption{Label: o})
	}
	actor := db.IssueActor{Kind: protocol.IssueActorBot, ID: f.captain.ID, Name: f.captain.Title}
	if by != "" {
		actor = db.IssueActor{Kind: protocol.IssueActorThread, ID: by, Name: "crew"}
	}
	iss, err := f.store.CreateIssueAsk(db.WithIssueActor(context.Background(), actor), f.ws, issueID, in)
	if err != nil {
		f.t.Fatal(err)
	}
	return iss
}

func answerOf(iss protocol.Issue, text string) issueAnswerItem {
	return issueAnswerItem{IssueID: iss.ID, AskID: iss.ActiveAsk.ID, Answer: text, Skipped: text == ""}
}

func (f *issueAnswersFixture) submit(tok string, items ...issueAnswerItem) []issueAnswerResult {
	f.t.Helper()
	rec := f.request(context.Background(), tok, http.MethodPost, "/api/issues/answers", map[string]any{"submissionId": randomHex(8), "items": items})
	var out struct {
		Results []issueAnswerResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil {
		f.t.Fatalf("submit = %d %s", rec.Code, rec.Body)
	}
	if len(out.Results) != len(items) {
		f.t.Fatalf("%d results for %d items", len(out.Results), len(items))
	}
	for i, r := range out.Results {
		if r.IssueID != items[i].IssueID || r.AskID != items[i].AskID {
			f.t.Fatalf("result %d is for %s/%s, want %s/%s", i, r.IssueID, r.AskID, items[i].IssueID, items[i].AskID)
		}
	}
	return out.Results
}

func (f *issueAnswersFixture) wantStatuses(got []issueAnswerResult, want ...issueAnswerStatus) {
	f.t.Helper()
	for i := range want {
		if got[i].Status != want[i] {
			f.t.Fatalf("result %d = %+v, want %s", i, got[i], want[i])
		}
	}
}

func (f *issueAnswersFixture) wake() commentWake {
	f.t.Helper()
	select {
	case w := <-f.calls:
		f.settle()
		// The turn's preamble lists the captain's issues too; only the message itself counts here.
		if at := strings.LastIndex(w.prompt, "[issue answer]"); at >= 0 {
			w.prompt = w.prompt[at:]
		}
		return w
	case <-time.After(5 * time.Second):
		f.t.Fatal("no thread woke")
		return commentWake{}
	}
}

// settle waits until no turn runs: a live turn takes input only from the person it acts for.
func (f *issueAnswersFixture) settle() {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var running int
		if err := f.store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM turns u JOIN threads t ON t.id = u.thread_id WHERE t.workspace_id = $1 AND (u.completed_at IS NULL OR t.status = 'running')`, f.ws).Scan(&running); err != nil {
			f.t.Fatal(err)
		}
		if running == 0 {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatal("a turn never ended")
		}
	}
}

func (f *issueAnswersFixture) noWake() {
	f.t.Helper()
	select {
	case w := <-f.calls:
		f.t.Fatalf("unexpected wake of %s:\n%s", w.threadID, w.prompt)
	case <-time.After(300 * time.Millisecond):
	}
}

func (f *issueAnswersFixture) resolutions(issueID string) int {
	f.t.Helper()
	evs, err := f.store.ListIssueEvents(context.Background(), issueID, db.IssueEventFilterAll, 100)
	if err != nil {
		f.t.Fatal(err)
	}
	n := 0
	for _, ev := range evs {
		if ev.Kind == protocol.IssueEventAnswered || ev.Kind == protocol.IssueEventSkipped {
			n++
		}
	}
	return n
}

// TON-387: one submission answers several questions, and each thread that asked hears once.
func TestSubmitIssueAnswersWakesEachAskerOnce(t *testing.T) {
	f := newIssueAnswersFixture(t)
	storage := f.ask("Storage", "Which backend?", "", "", "R2", "Local disk")
	notes := f.ask("Notes", "Who gets the notes?", "", "", "Everyone", "Beta")
	rename := f.ask("Rename", "Rename the bucket?", "", "")
	region := f.ask("Region", "Which region?", f.crew.ID, f.crew.ID)

	got := f.submit(f.alice, answerOf(storage, "Local disk"), answerOf(notes, "Beta today, everyone on Monday"), answerOf(rename, ""), answerOf(region, "eu-west"))
	f.wantStatuses(got, issueAnswerSent, issueAnswerSent, issueAnswerSent, issueAnswerSent)
	for i, r := range got {
		if r.Issue == nil || r.Issue.Status != protocol.IssueStatusInProgress || r.Issue.ActiveAsk != nil {
			t.Fatalf("result %d issue = %+v", i, r.Issue)
		}
	}

	wakes := []commentWake{f.wake(), f.wake()}
	f.noWake()
	captain := slices.IndexFunc(wakes, func(w commentWake) bool { return w.threadID == f.captain.ID })
	if captain < 0 || wakes[1-captain].threadID != f.crew.ID {
		t.Fatalf("woke %s and %s, want the captain and its crew once each", wakes[0].threadID, wakes[1].threadID)
	}
	all := wakes[captain].prompt
	for _, want := range []string{"[issue answer] 3 issues — Alice answered your questions:", storage.Code, notes.Code, rename.Code, "<<<\nLocal disk\n>>>", "<<<\nBeta today, everyone on Monday\n>>>", "Skipped without an answer"} {
		if !strings.Contains(all, want) {
			t.Errorf("captain's wake is missing %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, region.Code) || !strings.Contains(wakes[1-captain].prompt, "[issue answer] "+region.Code) {
		t.Errorf("the crew's answer went to the wrong thread:\n%s\n---\n%s", all, wakes[1-captain].prompt)
	}
}

// Someone else was faster on one question and another one was replaced: the rest still goes through.
func TestSubmitIssueAnswersReportsEachQuestion(t *testing.T) {
	f := newIssueAnswersFixture(t)
	mine := f.ask("Mine", "Ship today?", "", "")
	taken := f.ask("Taken", "Which backend?", "", "")
	replaced := f.ask("Replaced", "Old wording?", "", "")
	withdrawn := f.ask("Withdrawn", "Still needed?", "", "")
	f.wantStatuses(f.submit(f.alice, answerOf(taken, "R2")), issueAnswerSent)
	f.wake()
	current := f.askOn(replaced.ID, "New wording?", "")
	todo := protocol.IssueStatusTodo
	if _, err := f.store.UpdateIssueFields(context.Background(), f.ws, withdrawn.ID, db.IssuePatch{Status: &todo}); err != nil {
		t.Fatal(err)
	}

	got := f.submit(f.bea, answerOf(taken, "Local disk"), answerOf(replaced, "Yes"), answerOf(withdrawn, "Yes"), answerOf(mine, "Yes"),
		issueAnswerItem{IssueID: mine.ID, AskID: mine.ActiveAsk.ID}, issueAnswerItem{IssueID: "missing", AskID: "x", Answer: "Yes"})
	f.wantStatuses(got, issueAnswerTaken, issueAnswerChanged, issueAnswerChanged, issueAnswerSent, issueAnswerFailed, issueAnswerFailed)
	if got[0].By != "Alice" || got[0].Skipped || got[0].Issue == nil {
		t.Fatalf("taken = %+v, want Alice", got[0])
	}
	if got[1].Issue == nil || got[1].Issue.ActiveAsk == nil || got[1].Issue.ActiveAsk.ID != current.ActiveAsk.ID {
		t.Fatalf("changed must carry the new question: %+v", got[1].Issue)
	}
	if got[2].Issue == nil || got[2].Issue.Status != protocol.IssueStatusTodo {
		t.Fatalf("withdrawn must carry the issue as it is: %+v", got[2].Issue)
	}
	if got[5].Code != "not_found" || got[4].Error == "" {
		t.Fatalf("failed = %+v %+v", got[4], got[5])
	}
	if w := f.wake(); !strings.Contains(w.prompt, "[issue answer] "+mine.Code) || strings.Contains(w.prompt, taken.Code) {
		t.Fatalf("only the answer that went through is told:\n%s", w.prompt)
	}
	f.noWake()
}

// closingBody closes the browser tab once the server has read the request.
type closingBody struct {
	io.Reader
	close func()
}

func (b closingBody) Read(p []byte) (int, error) {
	defer b.close()
	return b.Reader.Read(p)
}

// A lost reply: the same submission again says "sent", records nothing new and wakes nobody. A
// browser that goes away mid-way does not cut the submission in half either.
func TestSubmitIssueAnswersTwiceAnswersOnce(t *testing.T) {
	f := newIssueAnswersFixture(t)
	a, b, c := f.ask("A", "First?", "", ""), f.ask("B", "Second?", "", ""), f.ask("C", "Third?", "", "")
	items := []issueAnswerItem{answerOf(a, "Yes"), answerOf(b, "")}
	gone, cancel := context.WithCancel(context.Background())
	body, err := json.Marshal(map[string]any{"submissionId": "closed-tab", "items": items})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/issues/answers", closingBody{bytes.NewReader(body), cancel}).WithContext(gone)
	req.Header.Set("Authorization", "Bearer "+f.bea)
	req.Header.Set("Content-Type", "application/json")
	f.h.ServeHTTP(httptest.NewRecorder(), req)
	if gone.Err() == nil {
		t.Fatal("the tab never closed")
	}
	if w := f.wake(); !strings.Contains(w.prompt, a.Code) || !strings.Contains(w.prompt, b.Code) {
		t.Fatalf("the whole submission is told:\n%s", w.prompt)
	}

	f.wantStatuses(f.submit(f.bea, append(items, answerOf(c, "Later"))...), issueAnswerSent, issueAnswerSent, issueAnswerSent)
	if n := []int{f.resolutions(a.ID), f.resolutions(b.ID), f.resolutions(c.ID)}; !slices.Equal(n, []int{1, 1, 1}) {
		t.Fatalf("resolutions per issue = %v, want one each", n)
	}
	if w := f.wake(); !strings.Contains(w.prompt, c.Code) || strings.Contains(w.prompt, a.Code) || strings.Contains(w.prompt, b.Code) {
		t.Fatalf("the retry tells only what is new:\n%s", w.prompt)
	}
	f.noWake()

	// Other words from the same person, or the same words from someone else, were not sent.
	f.wantStatuses(f.submit(f.bea, answerOf(a, "No")), issueAnswerTaken)
	f.wantStatuses(f.submit(f.alice, answerOf(a, "Yes")), issueAnswerTaken)
}

func TestTwoPeopleSubmitTheSameQuestions(t *testing.T) {
	f := newIssueAnswersFixture(t)
	a, b := f.ask("A", "First?", "", ""), f.ask("B", "Second?", "", "")
	results := make([][]issueAnswerResult, 2)
	done := make(chan struct{})
	for i, tok := range []string{f.alice, f.bea} {
		go func() {
			defer func() { done <- struct{}{} }()
			body := map[string]any{"submissionId": "same id", "items": []issueAnswerItem{answerOf(a, "from "+tok[:4]), answerOf(b, "from "+tok[:4])}}
			rec := f.request(context.Background(), tok, http.MethodPost, "/api/issues/answers", body)
			var out struct {
				Results []issueAnswerResult `json:"results"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			results[i] = out.Results
		}()
	}
	<-done
	<-done
	for q, iss := range []protocol.Issue{a, b} {
		statuses := []issueAnswerStatus{results[0][q].Status, results[1][q].Status}
		slices.Sort(statuses)
		if !slices.Equal(statuses, []issueAnswerStatus{issueAnswerSent, issueAnswerTaken}) || f.resolutions(iss.ID) != 1 {
			t.Fatalf("question %d: %v with %d resolutions", q, statuses, f.resolutions(iss.ID))
		}
	}
	f.wake()
}

// The same submission sent several times at once, and once more later: the first result for all of
// them, one resolution per question, and one wake with every answer.
func TestRepeatedSubmissionWakesOnce(t *testing.T) {
	f := newIssueAnswersFixture(t)
	const questions, copies = 8, 4
	items := make([]issueAnswerItem, questions)
	for i := range items {
		items[i] = answerOf(f.ask(fmt.Sprintf("Item %d", i), "Which colour?", "", ""), fmt.Sprintf("Indigo-%02d", i))
	}
	body := map[string]any{"submissionId": "one", "items": items}
	send := func() []issueAnswerResult {
		rec := f.request(context.Background(), f.bea, http.MethodPost, "/api/issues/answers", body)
		var out struct {
			Results []issueAnswerResult `json:"results"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil {
			t.Errorf("submission = %d %s", rec.Code, rec.Body)
		}
		return out.Results
	}
	replies := make([][]issueAnswerResult, copies)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range replies {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			replies[i] = send()
		}()
	}
	close(start)
	wg.Wait()

	w := f.wake()
	for i, item := range items {
		if !strings.Contains(w.prompt, item.Answer) || f.resolutions(item.IssueID) != 1 {
			t.Errorf("question %d: told %v, %d resolutions", i, strings.Contains(w.prompt, item.Answer), f.resolutions(item.IssueID))
		}
	}
	for _, results := range append(replies, send()) {
		if len(results) != questions {
			t.Fatalf("%d results, want %d", len(results), questions)
		}
		for _, r := range results {
			if r.Status != issueAnswerSent || r.Issue == nil || r.Issue.Status != protocol.IssueStatusInProgress {
				t.Fatalf("result %+v, want sent with the issue", r)
			}
		}
	}
	f.noWake()

	// The id alone never vouches for other answers, nor for another person's.
	body = map[string]any{"submissionId": "one", "items": []issueAnswerItem{{IssueID: items[0].IssueID, AskID: items[0].AskID, Answer: "Red"}}}
	f.wantStatuses(send(), issueAnswerTaken)
	body = map[string]any{"submissionId": "one", "items": items}
	rec := f.request(context.Background(), f.dora, http.MethodPost, "/api/issues/answers", body)
	if strings.Contains(rec.Body.String(), string(issueAnswerSent)) || strings.Contains(rec.Body.String(), "Indigo") {
		t.Fatalf("a reader got someone else's result: %s", rec.Body)
	}
}

// A server that stopped half way leaves answers nobody was told about: the next owner of the same
// submission tells all of them once, and nothing that was answered outside of it.
func TestTakenOverSubmissionTellsEverything(t *testing.T) {
	f := newIssueAnswersFixture(t)
	ctx := context.Background()
	day, colour, status, earlier := f.ask("Day", "Which day?", "", "", "Monday"), f.ask("Colour", "Which colour?", "", ""), f.ask("Status only", "x", "", ""), f.ask("Earlier", "Which hour?", "", "")
	needsYou, todo := protocol.IssueStatusNeedsYou, protocol.IssueStatusTodo
	for _, st := range []*protocol.IssueStatus{&todo, &needsYou} {
		if _, err := f.store.UpdateIssueFields(ctx, f.ws, status.ID, db.IssuePatch{Status: st}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.AddIssueComment(ctx, protocol.IssueComment{IssueID: status.ID, AuthorKind: "bot", AuthorID: f.captain.ID, Body: "Is the name fine?"}); err != nil {
		t.Fatal(err)
	}
	status, err := f.store.GetIssue(ctx, f.ws, status.ID)
	if err != nil || status.ActiveAsk == nil {
		t.Fatal(status.ActiveAsk, err)
	}
	f.wantStatuses(f.submit(f.alice, answerOf(earlier, "Noon")), issueAnswerSent)
	f.wake()

	items := []issueAnswerItem{answerOf(day, "Monday"), answerOf(status, "Yes, keep it"), answerOf(earlier, "Noon"), answerOf(colour, "Indigo")}
	actor := db.IssueActor{Kind: protocol.IssueActorUser, ID: f.captain.CreatedByUserID, Name: "Alice"}
	key := issueAnswerSubmissionKey(f.ws, actor.ID, "stopped", items)
	if owner, _, err := f.store.ClaimIssueAnswerSubmission(ctx, key, time.Now().Add(-issueAnswersLease-time.Second), issueAnswersLease); err != nil || !owner {
		t.Fatal(owner, err)
	}
	for _, it := range items[:2] {
		if _, err := f.store.AnswerIssueAsk(db.WithIssueActor(ctx, actor), f.ws, it.IssueID, db.AnswerIssueAskInput{AskID: it.AskID, Answer: it.Answer, Submission: key}); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		rec := f.request(ctx, f.alice, http.MethodPost, "/api/issues/answers", map[string]any{"submissionId": "stopped", "items": items})
		var out struct {
			Results []issueAnswerResult `json:"results"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil || len(out.Results) != len(items) {
			t.Fatalf("submission = %d %s", rec.Code, rec.Body)
		}
		f.wantStatuses(out.Results, issueAnswerSent, issueAnswerSent, issueAnswerSent, issueAnswerSent)
	}
	w := f.wake()
	f.noWake()
	for _, answer := range []string{"Monday", "Yes, keep it", "Indigo"} {
		if !strings.Contains(w.prompt, "<<<\n"+answer+"\n>>>") {
			t.Errorf("the wake misses %q:\n%s", answer, w.prompt)
		}
	}
	if strings.Contains(w.prompt, "Noon") || strings.Contains(w.prompt, "in their own words") {
		t.Errorf("the wake tells an answer given before, or lost the options:\n%s", w.prompt)
	}
	var left int
	if err := f.store.Pool().QueryRow(ctx, `SELECT jsonb_array_length(answered) FROM issue_answer_submissions WHERE key = $1`, key).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d answers stay in the submission (%v)", left, err)
	}
}

// When the result can't be stored nobody is woken, and the same submission sent again wakes once.
func TestUnfinishedSubmissionWakesOnlyOnRetry(t *testing.T) {
	f := newIssueAnswersFixture(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	day, colour := f.ask("Day", "Which day?", "", ""), f.ask("Colour", "Which colour?", "", "")
	items := []issueAnswerItem{answerOf(day, "Monday"), answerOf(colour, "Indigo")}
	send := func() *httptest.ResponseRecorder {
		return f.request(ctx, f.alice, http.MethodPost, "/api/issues/answers", map[string]any{"submissionId": "one", "items": items})
	}

	exec(`ALTER TABLE issue_answer_submissions ADD CONSTRAINT test_no_results CHECK (results IS NULL) NOT VALID`)
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `ALTER TABLE issue_answer_submissions DROP CONSTRAINT IF EXISTS test_no_results`)
	})
	if rec := send(); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("submission without a stored result = %d %s, want 503", rec.Code, rec.Body)
	}
	f.noWake()

	exec(`ALTER TABLE issue_answer_submissions DROP CONSTRAINT test_no_results`)
	exec(`UPDATE issue_answer_submissions SET claimed_at = claimed_at - make_interval(secs => $1)`, issueAnswersLease.Seconds()+1)
	for range 2 {
		var out struct {
			Results []issueAnswerResult `json:"results"`
		}
		rec := send()
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil || len(out.Results) != 2 {
			t.Fatalf("retry = %d %s", rec.Code, rec.Body)
		}
		f.wantStatuses(out.Results, issueAnswerSent, issueAnswerSent)
	}
	if w := f.wake(); !strings.Contains(w.prompt, "Monday") || !strings.Contains(w.prompt, "Indigo") {
		t.Fatalf("the retry tells everything:\n%s", w.prompt)
	}
	f.noWake()
	if f.resolutions(day.ID) != 1 || f.resolutions(colour.ID) != 1 {
		t.Fatal("want one resolution per question")
	}
}

// Someone's few questions are not lost behind many newer ones they can't answer.
func TestAnswerableListLimitsAfterRights(t *testing.T) {
	f := newIssueAnswersFixture(t)
	side, err := f.store.CreateThread(context.Background(), protocol.Thread{
		WorkspaceID: f.ws, TargetID: f.crew.TargetID, ProjectID: f.project, Cwd: f.crew.Cwd, Title: "Side", ParentThreadID: f.crew.ID,
		Harness: protocol.HarnessCodex, CreatedByUserID: f.crew.CreatedByUserID, Visibility: "workspace", RouteID: "subscription:codex", TitleSource: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.ask("Crew", "Which day?", f.crew.ID, f.crew.ID)
	f.ask("Side", "Which hour?", f.crew.ID, side.ID)
	for i := range 4 {
		f.ask(fmt.Sprintf("Other %d", i), "Which day?", "", "")
	}
	for name, tc := range map[string]struct {
		tok  string
		want int
	}{"crew editor": {f.carl, 2}, "captain editor": {f.bea, 2}, "reader": {f.dora, 0}} {
		rec := f.request(context.Background(), tc.tok, http.MethodGet, "/api/issues?answerable=true&limit=2&captainId="+f.captain.ID, nil)
		var got []protocol.Issue
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		if len(got) != tc.want {
			t.Errorf("%s sees %d questions, want %d", name, len(got), tc.want)
		}
	}
}

// Rights are per question: carl edits only the crew thread, dora reads, agents never answer.
func TestIssueAnswerRights(t *testing.T) {
	f := newIssueAnswersFixture(t)
	own := f.ask("Own", "Captain's question?", "", "")
	crews := f.ask("Crew", "Crew's question?", f.crew.ID, f.crew.ID)
	loose, err := f.store.CreateIssue(context.Background(), protocol.Issue{WorkspaceID: f.ws, ProjectID: f.project, AssignedThreadID: f.crew.ID, Title: "Crew issue without a captain", Status: protocol.IssueStatusTodo})
	if err != nil {
		t.Fatal(err)
	}
	loose = f.askOn(loose.ID, "And this one?", f.crew.ID)
	if _, err := f.store.CreateIssue(context.Background(), protocol.Issue{WorkspaceID: f.ws, ProjectID: f.project, CaptainID: f.captain.ID, Title: "Not asking", Status: protocol.IssueStatusTodo}); err != nil {
		t.Fatal(err)
	}

	list := func(tok string) []string {
		t.Helper()
		rec := f.request(context.Background(), tok, http.MethodGet, "/api/issues?answerable=true&status=needs_you&limit=250&captainId="+f.captain.ID, nil)
		var got []protocol.Issue
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		titles := make([]string, len(got))
		for i, iss := range got {
			titles[i] = iss.Title
		}
		slices.Sort(titles)
		return titles
	}
	for name, tc := range map[string]struct {
		tok  string
		want []string
	}{
		"owner": {f.alice, []string{"Crew", "Crew issue without a captain", "Own"}}, "captain editor": {f.bea, []string{"Crew", "Own"}},
		"crew editor": {f.carl, []string{"Crew", "Crew issue without a captain"}}, "reader": {f.dora, []string{}},
		"captain turn": {f.captainTurn, []string{}}, "crew turn": {f.crewTurn, []string{}}, "stranger": {f.stranger, []string{}},
	} {
		if got := list(tc.tok); !slices.Equal(got, tc.want) {
			t.Errorf("%s can answer %v, want %v", name, got, tc.want)
		}
	}

	both := []issueAnswerItem{answerOf(own, "Yes"), answerOf(crews, "Yes")}
	for name, tok := range map[string]string{"captain turn": f.captainTurn, "crew turn": f.crewTurn, "read-only key": f.readKey} {
		if rec := f.request(context.Background(), tok, http.MethodPost, "/api/issues/answers", map[string]any{"submissionId": "s", "items": both}); rec.Code != http.StatusForbidden {
			t.Errorf("%s = %d %s, want 403", name, rec.Code, rec.Body)
		}
	}
	got := f.submit(f.dora, both...)
	f.wantStatuses(got, issueAnswerFailed, issueAnswerFailed)
	if got[0].Code != "forbidden" {
		t.Errorf("reader = %+v", got[0])
	}
	if got := f.submit(f.stranger, both...); got[0].Code != "not_found" || got[1].Code != "not_found" || got[0].Issue != nil {
		t.Errorf("another workspace learns something: %+v", got)
	}
	f.noWake()
	f.wantStatuses(f.submit(f.carl, append(both, answerOf(loose, "Yes"))...), issueAnswerFailed, issueAnswerSent, issueAnswerSent)

	for name, body := range map[string]map[string]any{
		"no answers":    {"submissionId": "s", "items": []issueAnswerItem{}},
		"too many":      {"submissionId": "s", "items": make([]issueAnswerItem, maxIssueAnswerItems+1)},
		"no submission": {"items": both},
		"a long id":     {"submissionId": strings.Repeat("s", 101), "items": both},
	} {
		if rec := f.request(context.Background(), f.alice, http.MethodPost, "/api/issues/answers", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", name, rec.Code)
		}
	}
}
