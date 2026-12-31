package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// keptWork has a workspace with Cloud on a recorded provider.
type keptWork struct {
	*sharingFixture
	drv *fake.Driver
	svc *sandbox.Service
}

type failingSaver struct{}

func (failingSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	return sandbox.SavedWork{}, errors.New("no network")
}

// provenSaver saves everything, with a proof.
type provenSaver struct{}

func (provenSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SavedWork, error) {
	return sandbox.SavedWork{Branch: "ton/x", Commit: "0123456789abcdef", Complete: true}, nil
}

func newKeptWork(t *testing.T) *keptWork {
	t.Helper()
	f := newSharingFixture(t)
	ctx := context.Background()
	svcID := fmt.Sprintf("svc_kept_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.SaveRetryGap = "e2b", time.Millisecond
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: svcID,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example"})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	return &keptWork{sharingFixture: f, drv: drv, svc: svc}
}

// sandboxFor starts a sandbox for th. used: something ran in it.
func (k *keptWork) sandboxFor(th protocol.Thread, used bool) db.CloudSandboxRow {
	k.t.Helper()
	ctx := context.Background()
	st, err := k.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: k.teamWS.ID, OwnerUserID: k.creator.ID, ThreadID: th.ID, ProjectID: th.ProjectID, SkipAgentBootstrap: true})
	if err != nil {
		k.t.Fatal(err)
	}
	if used {
		if err := k.svc.Use(ctx, st.Row.ID); err != nil {
			k.t.Fatal(err)
		}
	}
	return k.row(st.Row.ID)
}

func (k *keptWork) row(id string) db.CloudSandboxRow {
	k.t.Helper()
	r, err := k.store.GetCloudSandbox(context.Background(), id)
	if err != nil {
		k.t.Fatal(err)
	}
	return r
}

// wait polls until the sandbox is in state: some routes end it in the background.
func (k *keptWork) wait(id string, state protocol.CloudSandboxState) {
	k.t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		got := k.row(id)
		if got.State == state {
			return
		}
		if time.Now().After(end) {
			k.t.Fatalf("sandbox %s (%s), want %s", got.State, got.EndReason, state)
		}
	}
}

func (k *keptWork) as(tok, method, path string, want int) string {
	return k.send(tok, method, path, nil, want)
}

func (k *keptWork) send(tok, method, path string, in any, want int) string {
	k.t.Helper()
	rec := k.do(tok, k.teamWS.ID, method, path, in)
	if rec.Code != want {
		k.t.Fatalf("%s %s: %d %s, want %d", method, path, rec.Code, rec.Body, want)
	}
	return rec.Body.String()
}

// A thread or a captain goes together with a used sandbox only when the person says so (TON-362).
func TestDeletingAThreadAsksAboutItsSandbox(t *testing.T) {
	k := newKeptWork(t)
	for _, captain := range []bool{false, true} {
		th := k.thread("workspace", captain)
		path := "/api/threads/" + th.ID
		if captain {
			path = "/api/bots/" + th.ID
		}
		r := k.sandboxFor(th, true)
		body := k.as(k.creatorTok, http.MethodDelete, path, http.StatusConflict)
		if !strings.Contains(body, `"sandbox_has_work"`) {
			t.Fatalf("captain %v: %s", captain, body)
		}
		if _, err := k.store.GetThread(k.ctx, th.ID); err != nil || k.row(r.ID).State != protocol.CloudSandboxRunning {
			t.Fatalf("captain %v: something was deleted: %v, sandbox %s", captain, err, k.row(r.ID).State)
		}
		if !strings.Contains(body, fmt.Sprintf(`"disks":[{"id":%q,"use":1}]`, r.ID)) {
			t.Fatalf("captain %v: the answer must name the disk and its use: %s", captain, body)
		}
		// Only exactly these disks and uses count as the person's decision.
		for _, other := range []string{"?deleteSandbox=true", "?disks=" + r.ID + ":2:0", "?disks=" + r.ID + ":1", "?disks=" + r.ProviderRef + ":1:0", "?disks=" + r.ID + ":1:0,other:1:0"} {
			k.as(k.creatorTok, http.MethodDelete, path+other, http.StatusConflict)
		}
		k.as(k.creatorTok, http.MethodDelete, path+"?disks="+r.ID+":1:0", http.StatusNoContent)
		k.wait(r.ID, protocol.CloudSandboxKilled)
	}
	unused := k.thread("workspace", false)
	r := k.sandboxFor(unused, false)
	k.as(k.creatorTok, http.MethodDelete, "/api/threads/"+unused.ID, http.StatusNoContent)
	k.wait(r.ID, protocol.CloudSandboxKilled)
}

func TestArchivingOrDeletingTheProjectKeepsTheSandbox(t *testing.T) {
	k := newKeptWork(t)
	proj, err := k.store.CreateProject(k.ctx, protocol.Project{WorkspaceID: k.teamWS.ID, Name: "Kept " + randomHex(3), TargetID: "tgt-" + k.teamWS.ID,
		Cwd: "/srv/kept", CreatedByUserID: k.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	th := k.thread("workspace", false)
	th.ProjectID = proj.ID
	r := k.sandboxFor(th, true)
	k.as(k.creatorTok, http.MethodDelete, "/api/projects/"+proj.ID, http.StatusNoContent)
	k.wait(r.ID, protocol.CloudSandboxPaused)

	archived := k.thread("workspace", false)
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPatch, "/api/threads/"+archived.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move to Cloud: %d %s", rec.Code, rec.Body)
	}
	r = k.sandboxFor(archived, true)
	if rec := k.do(k.creatorTok, k.teamWS.ID, http.MethodPatch, "/api/threads/"+archived.ID, map[string]any{"archived": true}); rec.Code != http.StatusOK {
		t.Fatalf("archive: %d %s", rec.Code, rec.Body)
	}
	k.wait(r.ID, protocol.CloudSandboxPaused)
}

// End says why the sandbox is kept. The second End deletes it.
func TestEndExplainsAKeptSandbox(t *testing.T) {
	k := newKeptWork(t)
	k.svc.SetWorkSaver(failingSaver{})
	th := k.thread("workspace", false)
	r := k.sandboxFor(th, true)
	end := "/api/cloud/sandboxes/" + r.ID + "/kill"
	seen := protocol.CloudEndSeen{CloudDiskUse: protocol.CloudDiskUse{Use: 1}}
	// Without the disk and use they saw, nobody ends work.
	if body := k.as(k.creatorTok, http.MethodPost, end, http.StatusConflict); !strings.Contains(body, `"sandbox_has_work"`) || k.row(r.ID).State != protocol.CloudSandboxRunning {
		t.Fatal(body)
	}
	body := k.send(k.creatorTok, http.MethodPost, end, seen, http.StatusConflict)
	if !strings.Contains(body, "Not saved: no network. The sandbox is paused and keeps the work at least until ") {
		t.Fatal(body)
	}
	// Everybody who reads the thread sees the date. The reason can name files, so only the owner sees it.
	date := k.row(r.ID).KeepUntil.UTC().Format("2006-01-02T15:04")
	for tok, owner := range map[string]bool{k.creatorTok: true, k.viewerTok: false} {
		body := k.as(tok, http.MethodGet, "/api/threads/"+th.ID+"/sandbox", http.StatusOK)
		if !strings.Contains(body, `"stateReason":"not_pushed"`) || !strings.Contains(body, `"keepUntil":"`+date) || strings.Contains(body, "no network") != owner {
			t.Fatalf("owner %v: %s", owner, body)
		}
	}
	// Somebody who still looks at the running sandbox was told that its work is saved first. That is not true any more.
	if body := k.send(k.creatorTok, http.MethodPost, end, seen, http.StatusConflict); !strings.Contains(body, `"sandbox_has_work"`) || k.row(r.ID).State != protocol.CloudSandboxPaused {
		t.Fatal(body)
	}
	seen.NoSave, seen.Failure = true, k.row(r.ID).SaveFailure
	k.send(k.creatorTok, http.MethodPost, end, seen, http.StatusOK)
	k.wait(r.ID, protocol.CloudSandboxKilled)
}

// A paused sandbox that can't be woken for its save stays, and the answer is the reason, not an outage of ton618 (TON-451).
func TestEndExplainsAPausedSandboxThatCannotBeWoken(t *testing.T) {
	k := newKeptWork(t)
	k.svc.SetWorkSaver(provenSaver{})
	r := k.sandboxFor(k.thread("workspace", false), true)
	if _, err := k.svc.Pause(k.ctx, r.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: k.creator.ID}, "user"); err != nil {
		t.Fatal(err)
	}
	k.drv.FailNext("connect", &sandbox.ProviderError{Op: "connect", Status: 429, Kind: sandbox.ErrNoRoom})
	end := "/api/cloud/sandboxes/" + r.ID + "/kill"
	seen := protocol.CloudEndSeen{CloudDiskUse: protocol.CloudDiskUse{Use: 1}}
	if body := k.send(k.creatorTok, http.MethodPost, end, seen, http.StatusConflict); !strings.Contains(body, "can't be woken to save its work") || !strings.Contains(body, "It stays paused and keeps the work at least until ") {
		t.Fatal(body)
	}
	if got := k.row(r.ID); got.State != protocol.CloudSandboxPaused || got.SaveFailedAt == nil {
		t.Fatalf("sandbox %s, failed %v", got.State, got.SaveFailedAt)
	}
	seen.NoSave, seen.Failure = true, k.row(r.ID).SaveFailure
	k.send(k.creatorTok, http.MethodPost, end, seen, http.StatusOK)
	k.wait(r.ID, protocol.CloudSandboxKilled)
}

// Only the sandbox's own person can say that they have seen the warning, and only while there is one.
func TestSeeingTheWarningCountsForTheOwnerOnly(t *testing.T) {
	k := newKeptWork(t)
	k.svc.SetWorkSaver(failingSaver{})
	r := k.sandboxFor(k.thread("workspace", false), true)
	path := "/api/cloud/sandboxes/" + r.ID + "/warned"
	seen := func() protocol.CloudDiskUse { return protocol.CloudDiskUse(k.row(r.ID).Disk()) }
	k.send(k.creatorTok, http.MethodPost, path, seen(), http.StatusConflict) // nothing is wrong yet
	k.send(k.creatorTok, http.MethodPost, "/api/cloud/sandboxes/"+r.ID+"/kill", protocol.CloudDiskUse{Use: 1}, http.StatusConflict)
	k.send(k.viewerTok, http.MethodPost, path, seen(), http.StatusForbidden)
	other := seen()
	other.Failure++
	k.send(k.creatorTok, http.MethodPost, path, other, http.StatusConflict)
	if k.row(r.ID).WarnedAt != nil {
		t.Fatal("only the owner's look at this failure is a warning")
	}
	k.send(k.creatorTok, http.MethodPost, path, seen(), http.StatusNoContent)
	first := k.row(r.ID).WarnedAt
	if first == nil {
		t.Fatal("the owner saw it")
	}
	k.send(k.creatorTok, http.MethodPost, path, seen(), http.StatusNoContent)
	if again := k.row(r.ID).WarnedAt; again == nil || !again.Equal(*first) {
		t.Fatalf("a later look moved the first one: %v, %v", first, again)
	}
}

// A request that may change files counts as a use before it reaches the sandbox. A read doesn't.
func TestBrowserEditsCountAsUse(t *testing.T) {
	k := newKeptWork(t)
	r := k.sandboxFor(k.thread("workspace", false), false)
	for method, want := range map[string]int64{http.MethodGet: 0, http.MethodPost: 1} {
		req, _ := http.NewRequest(method, "/", nil)
		if err := k.srv.countCloudEdit(withCloudEdit(k.ctx, req), r.ID); err != nil {
			t.Fatal(err)
		}
		if got := k.row(r.ID).UseCount; got < want || (want == 0 && got > 1) {
			t.Fatalf("%s: %d uses, want %d", method, got, want)
		}
	}
	if got := k.row(r.ID).UseCount; got != 1 {
		t.Fatalf("%d uses, want 1", got)
	}
	if _, err := k.svc.Pause(k.ctx, r.ID, sandbox.Actor{Kind: protocol.CloudActorUser}, "user"); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodPost, "/", nil)
	if err := k.srv.countCloudEdit(withCloudEdit(k.ctx, req), r.ID); !errors.Is(err, errSandboxNotRunning) {
		t.Fatalf("an edit in a paused sandbox = %v", err)
	}
}

// The first use comes after the route looked and before the thread is deleted: the deletion asks again.
func TestAUseDuringTheDeletionStopsIt(t *testing.T) {
	for _, path := range []string{"/api/threads/", "/api/bots/"} {
		t.Run(path, func(t *testing.T) {
			k := newKeptWork(t)
			th := k.thread("workspace", path == "/api/bots/")
			r := k.sandboxFor(th, false)
			peer := &turnsPeer{stubCloudPeer: &stubCloudPeer{}, stopped: map[string]int{}}
			k.srv.coordinator.SetPeerProxy(peer)
			ctx, cancel := context.WithTimeout(k.ctx, 60*time.Second)
			defer cancel()
			tx, err := k.store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			if _, err = tx.Exec(ctx, "SELECT id FROM threads WHERE id=$1 FOR UPDATE", th.ID); err != nil {
				t.Fatal(err)
			}
			reply := make(chan int, 1)
			go func() { reply <- k.do(k.creatorTok, k.teamWS.ID, http.MethodDelete, path+th.ID, nil).Code }()
			var waiting bool
			for until := time.Now().Add(20 * time.Second); !waiting && time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				// In a transaction Postgres goes on showing the connections of the first look, and the deletion may open its own later.
				if _, err = tx.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
					t.Fatal(err)
				}
				if err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND pg_backend_pid()=ANY(pg_blocking_pids(pid)) AND pid <> pg_backend_pid())").Scan(&waiting); err != nil {
					t.Fatal(err)
				}
			}
			if !waiting {
				_ = tx.Rollback(ctx)
				t.Fatalf("delete did not wait, response %d", <-reply)
			}
			if err = k.svc.Use(ctx, r.ID); err != nil {
				_ = tx.Rollback(ctx)
				<-reply
				t.Fatal(err)
			}
			if err = tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			code := <-reply
			if code == http.StatusNoContent {
				k.wait(r.ID, protocol.CloudSandboxKilled)
			}
			if len(peer.stopped) != 0 {
				t.Errorf("the refused deletion stopped the turns of %v", peer.stopped)
			}
			got := k.row(r.ID)
			if code != http.StatusConflict || got.State == protocol.CloudSandboxKilled {
				t.Errorf("unconfirmed delete returned %d, uses=%d permit=%s state=%s provider=%q", code, got.UseCount, got.EndPermit, got.State, k.drv.State(got.ProviderRef))
			}
		})
	}
}

// turnsPeer is a draining server on which every thread has a running turn.
type turnsPeer struct {
	*stubCloudPeer
	mu      sync.Mutex
	stopped map[string]int
}

func (p *turnsPeer) ActiveTurnID(threadID string) string {
	if p.stops(threadID) > 0 {
		return ""
	}
	return "turn-live"
}

// CancelTurn would keep the background work of a turn: a deletion must not use it.
func (p *turnsPeer) CancelTurn(_ context.Context, threadID string) error {
	return p.count(threadID, 100)
}
func (p *turnsPeer) StopAll(_ context.Context, threadID string) error { return p.count(threadID, 1) }

func (p *turnsPeer) count(threadID string, n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopped[threadID] += n
	return nil
}

func (p *turnsPeer) stops(threadID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped[threadID]
}

// A refused deletion stops nobody's turn. One that works stops the turns of everything that went with it: the captain, its
// side and integration threads, and its crew.
func TestDeletionStopsTurnsOnlyWhenItWorks(t *testing.T) {
	k := newKeptWork(t)
	captain := k.thread("workspace", true)
	want := []string{captain.ID}
	for _, th := range []protocol.Thread{{Title: "side", ParentThreadID: captain.ID}, {Title: "chat", IntegrationBotID: captain.ID}, {Title: "crew", CaptainID: captain.ID}} {
		th.WorkspaceID, th.TargetID, th.CreatedByUserID, th.Harness, th.Status = k.teamWS.ID, captain.TargetID, k.creator.ID, captain.Harness, captain.Status
		out, err := k.store.CreateThread(k.ctx, th)
		if err != nil {
			t.Fatal(err)
		}
		want = append(want, out.ID)
	}
	side, err := k.store.CreateThread(k.ctx, protocol.Thread{Title: "side of the crew", ParentThreadID: want[len(want)-1], WorkspaceID: k.teamWS.ID,
		TargetID: captain.TargetID, CreatedByUserID: k.creator.ID, Harness: captain.Harness, Status: captain.Status})
	if err != nil {
		t.Fatal(err)
	}
	want = append(want, side.ID)
	r := k.sandboxFor(captain, true)
	peer := &turnsPeer{stubCloudPeer: &stubCloudPeer{}, stopped: map[string]int{}}
	k.srv.coordinator.SetPeerProxy(peer)
	path := "/api/bots/" + captain.ID
	k.as(k.creatorTok, http.MethodDelete, path, http.StatusConflict)
	if len(peer.stopped) != 0 {
		t.Fatalf("a refused deletion stopped %v", peer.stopped)
	}
	k.as(k.creatorTok, http.MethodDelete, path+"?disks="+r.ID+":1:0", http.StatusNoContent)
	k.wait(r.ID, protocol.CloudSandboxKilled) // the turns are stopped before that
	for _, id := range want {
		if n := peer.stops(id); n != 1 {
			t.Errorf("thread %s stopped %d times, want once and with its background work", id, n)
		}
	}
	if _, err := k.store.GetThread(k.ctx, side.ID); err != nil {
		t.Errorf("the side thread of the crew: %v", err)
	}
}

// seenNow is a sandbox as a person sees it at this moment.
func seenNow(t *testing.T, store *db.DB, id string) sandbox.Seen {
	t.Helper()
	r, err := store.GetCloudSandbox(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return sandbox.Seen{Disk: r.Disk(), NoSave: true}
}
