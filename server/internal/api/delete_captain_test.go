package api

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// countedStream is a chat connection that says whether it runs.
type countedStream struct{ live *atomic.Int32 }

func (c countedStream) Start(ctx context.Context) error {
	c.live.Add(1)
	defer c.live.Add(-1)
	<-ctx.Done()
	return nil
}

// Its creator and workspace admins delete a captain (TON-498). Nobody it is only shared with does, and no agent.
func TestWhoMayDeleteACaptain(t *testing.T) {
	f := newSharingFixture(t)
	captain := f.thread("workspace", true)
	path := "/api/bots/" + captain.ID
	own, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, captain.ID, "tu-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who, tok, ws, code string
		status             int
	}{
		{"editor", f.editorTok, f.teamWS.ID, "owner_only", http.StatusForbidden},
		{"viewer", f.viewerTok, f.teamWS.ID, "read_only", http.StatusForbidden},
		{"outsider", f.outsideTok, f.otherWS.ID, "", http.StatusNotFound},
		{"its own agent", own, "", "", http.StatusForbidden},
	} {
		rec := f.do(c.tok, c.ws, http.MethodDelete, path, nil)
		if rec.Code != c.status || (c.code != "" && codeOf(rec) != c.code) {
			t.Errorf("%s: %d %s, want %d %s", c.who, rec.Code, rec.Body, c.status, c.code)
		}
		if _, err := f.store.GetThread(f.ctx, captain.ID); err != nil {
			t.Fatalf("%s: the captain is gone: %v", c.who, err)
		}
	}
	for _, tok := range []string{f.adminTok, f.creatorTok} {
		th := f.thread("workspace", true)
		if rec := f.do(tok, f.teamWS.ID, http.MethodDelete, "/api/bots/"+th.ID, nil); rec.Code != http.StatusNoContent {
			t.Errorf("delete: %d %s", rec.Code, rec.Body)
		}
	}
}

// On the server's own computer an agent calls as the local owner and only names its thread.
func TestALocalAgentDeletesNoCaptain(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	svc := auth.NewService(store, kv.NewMemory(), config.Config{AuthMode: "local"}, auth.Options{})
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, Auth: svc})
	captain, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Cap", IsCaptain: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), captain.ID) })
	router := srv.Router()
	remove := func(path, acting string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodDelete, path+captain.ID, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8618"
		req.Header.Set(ActingThreadHeader, acting)
		req.Header.Set("Origin", "http://127.0.0.1:8618") // a person in the browser
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/api/bots/", "/api/threads/"} {
		if rec := remove(path, captain.ID); rec.Code != http.StatusForbidden || codeOf(rec) != "people_only" {
			t.Errorf("agent on %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := remove("/api/bots/", ""); rec.Code != http.StatusNoContent {
		t.Errorf("the owner: %d %s", rec.Code, rec.Body)
	}
}

// What the question before the deletion says: what goes, what is archived, what stays.
func TestWhatGoesWithACaptain(t *testing.T) {
	for _, visibility := range []string{"workspace", "private"} {
		t.Run(visibility, func(t *testing.T) {
			f := newSharingFixture(t)
			var live atomic.Int32
			mgr := connectors.NewManager(connectors.Deps{
				Store: f.store, Sender: nopSender{}, Logger: log.New(io.Discard, "", 0),
				NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return &apiFakeLark{} },
				NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
					return countedStream{&live}
				},
			})
			t.Cleanup(func() { mgr.Close(context.Background()) })
			f.srv.connectors = mgr

			captain := f.thread(visibility, true)
			crew, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: captain.TargetID, CreatedByUserID: f.creator.ID,
				Visibility: visibility, Title: "crew", Harness: captain.Harness, Status: captain.Status, CaptainID: captain.ID})
			if err != nil {
				t.Fatal(err)
			}
			issue, err := f.store.CreateIssue(f.ctx, protocol.Issue{WorkspaceID: f.teamWS.ID, Title: "work", CaptainID: captain.ID, Status: "todo", Priority: "none"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.CreateFlow(f.ctx, db.NewFlow{WorkspaceID: f.teamWS.ID, CaptainID: captain.ID, Title: "flow"}); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.CreateWakeup(f.ctx, db.WakeupRow{WorkspaceID: f.teamWS.ID, ThreadWakeup: protocol.ThreadWakeup{ThreadID: captain.ID, Message: "later"}}, time.Now().Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.Pool().Exec(f.ctx, `INSERT INTO captain_memories (id, workspace_id, captain_id, text) VALUES ($1, $2, $3, 'note')`, "mem-"+randomHex(4), f.teamWS.ID, captain.ID); err != nil {
				t.Fatal(err)
			}
			conn, err := f.store.CreateConnector(f.ctx, protocol.Connector{WorkspaceID: f.teamWS.ID, Kind: protocol.ConnectorKindLark, Name: "chat", BotID: captain.ID, Enabled: true,
				Lark: &protocol.LarkConnectorConfig{AppID: "cli_" + randomHex(4), AppSecret: "x", Domain: "feishu"}})
			if err != nil {
				t.Fatal(err)
			}
			mgr.Reload(f.ctx, conn.ID)
			eventually(t, "the chat connection starts", func() bool { return live.Load() == 1 })

			if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodDelete, "/api/bots/"+captain.ID, nil); rec.Code != http.StatusNoContent {
				t.Fatalf("delete: %d %s", rec.Code, rec.Body)
			}
			eventually(t, "the chat connection ends", func() bool { return live.Load() == 0 })
			for _, table := range []string{"captain_memories WHERE captain_id", "flows WHERE captain_id", "thread_wakeups WHERE thread_id", "connectors WHERE bot_id", "threads WHERE id"} {
				var n int
				if err := f.store.Pool().QueryRow(f.ctx, "SELECT count(*) FROM "+table+" = $1", captain.ID).Scan(&n); err != nil || n != 0 {
					t.Errorf("%s: %d rows left, %v", table, n, err)
				}
			}
			if got, err := f.store.GetThread(f.ctx, crew.ID); err != nil || !got.Archived {
				t.Errorf("crew: archived=%v, %v", got.Archived, err)
			}
			got, err := f.store.GetIssue(f.ctx, f.teamWS.ID, issue.ID)
			if visibility == "private" {
				if err == nil {
					t.Error("the issue of a private captain is still in the workspace")
				}
			} else if err != nil || got.CaptainID != "" {
				t.Errorf("issue: captain %q, %v", got.CaptainID, err)
			}
		})
	}
}

// The menu of a row says "Mark as read" for a captain that the person marked, in the list as on the page.
func TestCaptainsListHasThePersonsUnreadMark(t *testing.T) {
	f := newSharingFixture(t)
	marked, other := f.thread("workspace", true), f.thread("workspace", true)
	if rec := f.do(f.editorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+marked.ID+"/unread", nil); rec.Code != http.StatusOK {
		t.Fatalf("mark: %d %s", rec.Code, rec.Body)
	}
	for tok, want := range map[string][]string{f.editorTok: {marked.ID}, f.creatorTok: nil} {
		var cards []protocol.CaptainCard
		_ = json.Unmarshal(f.do(tok, f.teamWS.ID, http.MethodGet, "/api/captains", nil).Body.Bytes(), &cards)
		var unread []string
		for _, c := range cards {
			if c.Unread {
				unread = append(unread, c.ID)
			}
		}
		if len(cards) != 2 || !slices.Equal(unread, want) {
			t.Errorf("%d captains, unread %v, want %v (other %s)", len(cards), unread, want, other.ID)
		}
	}
}

// The crew stays, archived, and so does what is in its cloud sandboxes: as when a person archives a thread.
func TestSandboxOfADeletedCaptainsCrewIsKept(t *testing.T) {
	k := newKeptWork(t)
	k.svc.SetWorkSaver(provenSaver{})
	captain := k.thread("workspace", true)
	crew := k.thread("workspace", false)
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPatch, "/api/threads/"+crew.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move to Cloud: %d %s", rec.Code, rec.Body)
	}
	if _, err := k.store.SetThreadCaptain(k.ctx, crew.ID, captain.ID); err != nil {
		t.Fatal(err)
	}
	r := k.sandboxFor(crew, true)
	k.as(k.creatorTok, http.MethodDelete, "/api/bots/"+captain.ID, http.StatusNoContent)
	k.wait(r.ID, protocol.CloudSandboxPaused)
	if got, err := k.store.GetThread(k.ctx, crew.ID); err != nil || !got.Archived {
		t.Errorf("crew: archived=%v, %v", got.Archived, err)
	}
}

// A crew thread that a person restored is theirs again: its sandbox runs on, also when nothing works in it yet.
func TestSandboxOfARestoredCrewThreadRunsOn(t *testing.T) {
	k := newKeptWork(t)
	k.svc.SetWorkSaver(provenSaver{})
	crew := k.thread("workspace", false)
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPatch, "/api/threads/"+crew.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move to Cloud: %d %s", rec.Code, rec.Body)
	}
	r := k.sandboxFor(crew, true)
	then := db.CloudDiskUse{ID: r.ID, Use: r.UseCount}
	k.svc.RestUnused(k.ctx, then)
	if got := k.row(r.ID); got.State != protocol.CloudSandboxRunning {
		t.Fatalf("an open thread: sandbox %s", got.State)
	}
	if _, err := k.store.Pool().Exec(k.ctx, `UPDATE threads SET archived = TRUE, status = 'archived' WHERE id = $1`, crew.ID); err != nil {
		t.Fatal(err)
	}
	k.svc.RestUnused(k.ctx, db.CloudDiskUse{ID: r.ID, Use: then.Use - 1})
	if got := k.row(r.ID); got.State != protocol.CloudSandboxRunning {
		t.Fatalf("used since: sandbox %s", got.State)
	}
	k.svc.RestUnused(k.ctx, then)
	if got := k.row(r.ID); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("archived and unused: sandbox %s", got.State)
	}
}
