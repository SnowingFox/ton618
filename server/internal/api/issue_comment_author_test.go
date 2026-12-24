package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// commentWakeRunner records every turn the issue comment wakes start, with the env it was given.
type commentWakeRunner struct {
	calls chan commentWake
}

type commentWake struct {
	threadID string
	prompt   string
	env      map[string]string
}

func (r *commentWakeRunner) ID() protocol.HarnessID { return protocol.HarnessCodex }

func (r *commentWakeRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.calls <- commentWake{threadID: req.ThreadID, prompt: req.Prompt, env: req.ExtraEnv}
	return &issueWakeFakeTurn{}, nil
}

// subscriptionsByUser hands each user their own subscription token and records who asked.
type subscriptionsByUser struct {
	mu    sync.Mutex
	asked []string
}

func (s *subscriptionsByUser) CredentialFor(_ context.Context, userID string, _ protocol.HarnessID, _ string) (*subscriptions.Credential, error) {
	s.mu.Lock()
	s.asked = append(s.asked, userID)
	s.mu.Unlock()
	return &subscriptions.Credential{ConnectionID: "conn-" + userID, Env: map[string]string{"TEST_SUBSCRIPTION_OWNER": "sk-sub-" + userID}}, nil
}

// TestIssueCommentAuthorIsTheCaller is the TON-125 regression. The author of an issue comment is
// always the authenticated caller, whatever authorKind/authorId/authorName the body claims, for
// sessions, API keys, turn tokens (bot and crew), the acting-thread header and Lark /issue; and the
// turn a comment wakes runs as the person who wrote it, with their own subscription credential,
// never the thread owner's.
func TestIssueCommentAuthorIsTheCaller(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	isolatedGit(t, base, "init", "-q") // project threads start only in a Git repository (TON-367)

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, wsA := provision("alice")   // owner of workspace A
	carol, wsC := provision("carol")   // plain member of A
	mallory, wsB := provision("mallo") // another workspace
	if err := store.AddWorkspaceMember(ctx, wsA.ID, carol.ID, "member"); err != nil {
		t.Fatalf("add carol: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsB.ID, wsC.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, carol.ID, mallory.ID})
	})

	// Workspace A runs on an embedded node, so woken turns really start (on the fake runner).
	nodeID := "node-ton125-" + randomHex(3)
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: wsA.ID, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatalf("node: %v", err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-ton125-" + randomHex(3), WorkspaceID: wsA.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: base})
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	proj, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: wsA.ID, Name: "TON-125 " + randomHex(3), TargetID: tgt.ID, Cwd: base, IssuePrefix: "S" + strings.ToUpper(randomHex(2))})
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	newThread := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.WorkspaceID, th.TargetID, th.ProjectID, th.Cwd = wsA.ID, tgt.ID, proj.ID, base
		th.Harness, th.CreatedByUserID, th.TitleSource = protocol.HarnessCodex, alice.ID, "user"
		// carol edits alice's workspace threads (TON-116): a comment wakes only threads its
		// author may change; what is tested here is whose identity the wake runs as. The private
		// thread stays alice's alone.
		if th.Visibility != "private" {
			th.EditorUserIDs = []string{carol.ID}
		}
		th.RouteID = "subscription:codex"
		created, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatalf("thread %q: %v", th.Title, err)
		}
		return created
	}
	// alice's bot (auto-wake on), her crew thread assigned to the issue, and her private thread.
	bot := newThread(protocol.Thread{Title: "Alice bot " + randomHex(2), IsCaptain: true, BotHome: filepath.Join(base, "bot-home")})
	crew := newThread(protocol.Thread{Title: "Alice crew", CaptainID: bot.ID})
	private := newThread(protocol.Thread{Title: "Alice private", Visibility: "private"})
	iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: wsA.ID, ProjectID: proj.ID, CaptainID: bot.ID, AssignedThreadID: crew.ID, Title: "Spoof target", Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)

	calls := make(chan commentWake, 16)
	hub := node.NewNodeHub(wsA.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, wsA.ID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&commentWakeRunner{calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetCrewWakeDebounce(10 * time.Second)
	coord.SetStrictNodeTenancy(true)
	coord.SetTurnTokenIssuer(authSvc)
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:codex"}}
	})
	subs := &subscriptionsByUser{}
	coord.SetSubscriptionCredentials(subs)
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})
	router := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, NodeHub: hub, Coordinator: coord, RealtimeHub: realtime.NewHub(store)}).Router()

	session := func(ws, uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok, carolTok, malloryTok := session(wsA.ID, alice.ID), session(wsA.ID, carol.ID), session(wsB.ID, mallory.ID)
	carolKey, err := authSvc.CreateAPIKey(ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsA.ID, UserID: carol.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "carol-threads", Scopes: []auth.Scope{auth.ScopeThreads}})
	if err != nil {
		t.Fatalf("carol key: %v", err)
	}
	crewTurnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, alice.ID, crew.ID, "tu-crew-125", "", "", time.Hour)
	if err != nil {
		t.Fatalf("crew turn token: %v", err)
	}
	botTurnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, alice.ID, bot.ID, "tu-bot-125", "", "", time.Hour)
	if err != nil {
		t.Fatalf("bot turn token: %v", err)
	}

	spoof := map[string]any{"authorKind": "user", "authorId": alice.ID, "authorName": "alice"}
	post := func(tok string, body map[string]any, headers ...string) (int, protocol.IssueComment) {
		t.Helper()
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		req := httptest.NewRequest(http.MethodPost, "/api/issues/"+iss.ID+"/comments", &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		var c protocol.IssueComment
		_ = json.Unmarshal(rec.Body.Bytes(), &c)
		return rec.Code, c
	}
	with := func(extra map[string]any, body string) map[string]any {
		out := map[string]any{"body": body}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	stored := func(commentID string) protocol.IssueComment {
		t.Helper()
		detail, err := store.GetIssueDetail(ctx, wsA.ID, iss.ID)
		if err != nil {
			t.Fatalf("issue detail: %v", err)
		}
		for _, c := range detail.Comments {
			if c.ID == commentID {
				return c
			}
		}
		t.Fatalf("comment %s not stored", commentID)
		return protocol.IssueComment{}
	}
	wantAuthor := func(label string, c protocol.IssueComment, kind protocol.IssueActorKind, id, name string) {
		t.Helper()
		for _, got := range []protocol.IssueComment{c, stored(c.ID)} {
			if got.AuthorKind != string(kind) || got.AuthorID != id || got.AuthorName != name {
				t.Fatalf("%s: author = %s/%s/%q, want %s/%s/%q", label, got.AuthorKind, got.AuthorID, got.AuthorName, kind, id, name)
			}
		}
	}
	nextWake := func(label, wantThread string) commentWake {
		t.Helper()
		select {
		case w := <-calls:
			if w.threadID != wantThread {
				t.Fatalf("%s: woke %s, want %s (%q)", label, w.threadID, wantThread, w.prompt)
			}
			_ = coord.WaitThreadIdle(ctx, w.threadID)
			return w
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: no wake on %s", label, wantThread)
			return commentWake{}
		}
	}
	noWake := func(label string) {
		t.Helper()
		select {
		case w := <-calls:
			t.Fatalf("%s: must not wake anything, woke %s: %q", label, w.threadID, w.prompt)
		case <-time.After(300 * time.Millisecond):
		}
	}
	lastTurnUser := func(threadID string) string {
		t.Helper()
		turns, err := store.ListTurns(ctx, threadID)
		if err != nil || len(turns) == 0 {
			t.Fatalf("turns of %s: %v (%d)", threadID, err, len(turns))
		}
		return turns[len(turns)-1].UserID
	}

	// 1. The reported repro: carol (session) posts with alice's identity in the body. The comment is
	// carol's, and the assigned crew thread wakes as carol with carol's subscription, not alice's.
	code, c := post(carolTok, with(spoof, "r2 from carol"))
	if code != http.StatusCreated {
		t.Fatalf("carol comment: %d", code)
	}
	wantAuthor("carol session", c, protocol.IssueActorUser, carol.ID, "carol")
	w := nextWake("carol session", crew.ID)
	if !strings.Contains(w.prompt, "carol commented:") || strings.Contains(w.prompt, "alice commented") {
		t.Fatalf("wake prompt names the wrong author:\n%s", w.prompt)
	}
	// carol's turn may carry carol's own subscription or none (the target's CLI login), never alice's.
	if got := w.env["TEST_SUBSCRIPTION_OWNER"]; got != "" && got != "sk-sub-"+carol.ID {
		t.Fatalf("carol's comment woke alice's thread with someone else's subscription token %q", got)
	}
	if got := lastTurnUser(crew.ID); got != carol.ID {
		t.Fatalf("woken turn sender = %q, want carol %q", got, carol.ID)
	}
	if src := func() *protocol.MessageSource {
		turns, _ := store.ListTurns(ctx, crew.ID)
		return turns[len(turns)-1].Source
	}(); src == nil || src.Author != "carol" || src.AuthorKind != "user" {
		t.Fatalf("wake source = %+v, want author carol", src)
	}

	// 2. Same with carol's API key, and with a bot authorKind claim: still carol, a person.
	code, c = post(carolKey.Secret, with(map[string]any{"authorKind": "bot", "authorId": bot.ID, "authorName": "Alice bot"}, "from carol's key"))
	if code != http.StatusCreated {
		t.Fatalf("carol key comment: %d", code)
	}
	wantAuthor("carol api key", c, protocol.IssueActorUser, carol.ID, "carol")
	nextWake("carol api key", crew.ID)
	if got := lastTurnUser(crew.ID); got != carol.ID {
		t.Fatalf("api key wake sender = %q, want carol", got)
	}

	// 3. carol cannot borrow alice's thread identity with the acting-thread header either.
	code, c = post(carolTok, map[string]any{"body": "acting as alice's crew"}, ActingThreadHeader, crew.ID)
	if code != http.StatusCreated {
		t.Fatalf("carol acting comment: %d", code)
	}
	wantAuthor("carol acting header", c, protocol.IssueActorUser, carol.ID, "carol")
	nextWake("carol acting header", crew.ID)

	// 4. alice's own comment wakes her thread as alice, with her own subscription.
	subs.mu.Lock()
	subs.asked = nil
	subs.mu.Unlock()
	code, c = post(aliceTok, with(map[string]any{"authorId": carol.ID, "authorName": "carol"}, "alice here"))
	if code != http.StatusCreated {
		t.Fatalf("alice comment: %d", code)
	}
	wantAuthor("alice session", c, protocol.IssueActorUser, alice.ID, "alice")
	w = nextWake("alice session", crew.ID)
	if got := lastTurnUser(crew.ID); got != alice.ID {
		t.Fatalf("alice wake sender = %q", got)
	}
	if got := w.env["TEST_SUBSCRIPTION_OWNER"]; got != "sk-sub-"+alice.ID {
		t.Fatalf("alice's own wake should carry her subscription, got %q", got)
	}

	// 5. Agents: a crew turn token comments as its thread, a bot turn token as its bot, whatever
	// the body says, and neither wakes anything (no loops, no turn as a person).
	code, c = post(crewTurnTok, with(spoof, "crew done"))
	if code != http.StatusCreated {
		t.Fatalf("crew token comment: %d", code)
	}
	wantAuthor("crew turn token", c, protocol.IssueActorThread, crew.ID, "Alice crew")
	code, c = post(botTurnTok, with(spoof, "@"+crew.Code+" bot ack"))
	if code != http.StatusCreated {
		t.Fatalf("bot token comment: %d", code)
	}
	wantAuthor("bot turn token", c, protocol.IssueActorBot, bot.ID, bot.Title)
	noWake("agent comments")

	// 6. The `ton` CLI on alice's paired device signs in as alice and names its thread in the
	// acting-thread header: the comment is the crew thread's, and wakes nothing.
	code, c = post(aliceTok, map[string]any{"body": "crew via device CLI"}, ActingThreadHeader, crew.ID)
	if code != http.StatusCreated {
		t.Fatalf("alice acting comment: %d", code)
	}
	wantAuthor("alice acting as her crew", c, protocol.IssueActorThread, crew.ID, "Alice crew")
	noWake("device CLI agent comment")

	// 7. An issue assigned to alice's private thread is hidden (404) from carol (TON-261) and
	// never wakes the private thread; even mentioning the private thread on a visible issue never wakes it.
	if _, err := store.Pool().Exec(ctx, `UPDATE issues SET assigned_thread_id = $2, captain_id = NULL WHERE id = $1`, iss.ID, private.ID); err != nil {
		t.Fatalf("reassign: %v", err)
	}
	code, _ = post(carolTok, map[string]any{"body": "poke the private thread"})
	if code != http.StatusNotFound {
		t.Fatalf("carol private poke: %d, want 404", code)
	}
	noWake("carol on a private thread")

	// 8. Another workspace's user cannot comment on the issue at all.
	if code, _ = post(malloryTok, with(spoof, "cross-tenant")); code != http.StatusNotFound {
		t.Fatalf("mallory comment: %d, want 404", code)
	}

	// 9. Lark /issue files as the linked person (or the bot when unlinked), never anyone else.
	conn := protocol.Connector{ID: "conn-125", WorkspaceID: wsA.ID, BotID: bot.ID}
	var creator connectors.IssueCreator = NewChatIssueCreator(store, "", nil)
	chatIss, _, err := creator.CreateIssueFromChat(ctx, conn, carol.ID, "From Lark "+randomHex(2), "")
	if err != nil {
		t.Fatalf("chat issue: %v", err)
	}
	events, err := store.ListIssueEvents(ctx, chatIss.ID, "", 10)
	if err != nil || len(events) == 0 || events[0].ActorKind != protocol.IssueActorUser || events[0].ActorID != carol.ID {
		t.Fatalf("lark /issue events = %+v (%v), want carol", events, err)
	}
}
