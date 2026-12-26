package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

type prepaidFake struct{ *fake.Driver }

func (prepaidFake) Balance(context.Context, sandbox.CallMeta) (sandbox.Balance, error) {
	return sandbox.Balance{USD: 4.5, At: time.Now(), MemoryMB: 32768}, nil
}

// Everybody reads what their own sandboxes use, and the provider account's numbers only the operator (TON-426).
func TestCloudMemory(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	svcID := fmt.Sprintf("svc_memory_%d", time.Now().UnixNano())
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
	cfg.Provider, cfg.Person.MemoryMB, cfg.Person.Running, cfg.IdleAfter, cfg.PausedRetention = "e2b", 200*1024, 16, time.Hour, time.Hour
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "memory-test", ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return prepaidFake{drv}, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	start := func(user string) (protocol.Thread, *sandbox.Started) {
		t.Helper()
		th := f.thread("private", false)
		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, OwnerUserID: user, ThreadID: th.ID, TurnID: "trn_" + th.ID})
		if err != nil {
			t.Fatal(err)
		}
		return th, st
	}
	resting, st := start(f.creator.ID)
	svc.Hold(ctx, st, "t", "t")(ctx)
	if _, err := svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, "user"); err != nil {
		t.Fatal(err)
	}
	working, st := start(f.creator.ID)
	defer svc.Hold(ctx, st, "t", "t")(ctx)
	hidden, theirs := start(f.viewer.ID) // the thread is the creator's own, and private

	project, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "Repo", RepoURL: "https://github.com/acme/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE threads SET project_id = $1 WHERE id = ANY($2)`, project.ID, []string{resting.ID, working.ID, hidden.ID}); err != nil {
		t.Fatal(err)
	}

	read := func(tok string) (protocol.CloudMemory, string) {
		t.Helper()
		rec := f.do(tok, f.teamWS.ID, "GET", "/api/cloud/memory", nil)
		var out protocol.CloudMemory
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out, rec.Body.String()
	}
	size := st.Row.MemoryMB
	got, raw := read(f.creatorTok)
	if got.Running != 1 || got.AllowedRunning != 16 || got.UsedMB != size || got.AllowedMB != 200*1024 || len(got.Sandboxes) != 2 || strings.Contains(raw, theirs.Row.ID) {
		t.Fatalf("the creator reads %s", raw)
	}
	// "Working since" is the beginning of the turn, not of the sandbox.
	if _, err := f.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET last_running_at = NOW() - INTERVAL '2 hours', last_active_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, st.Row.ID); err != nil {
		t.Fatal(err)
	}
	got, _ = read(f.creatorTok)
	for _, u := range got.Sandboxes {
		busy := u.ThreadID == working.ID
		if since, err := time.Parse(time.RFC3339, u.Since); err != nil || (busy && (time.Since(since) < 9*time.Minute || time.Since(since) > 11*time.Minute)) {
			t.Errorf("since %s, %v", u.Since, err)
		}
		if (!busy && u.ThreadID != resting.ID) || u.Working != busy || (u.State == protocol.CloudSandboxRunning) != busy || u.MemoryMB != size || u.Since == "" || u.ThreadCode == "" || u.ProjectID != project.ID {
			t.Errorf("%+v", u)
		}
	}
	if strings.Contains(raw, "service") || strings.Contains(raw, "balance") {
		t.Errorf("the account's numbers go to somebody who isn't the operator: %s", raw)
	}
	if got, raw := read(f.viewerTok); got.UsedMB != size || len(got.Sandboxes) != 1 || got.Sandboxes[0].ID != theirs.Row.ID || strings.Contains(raw, hidden.ID) || got.Sandboxes[0].ThreadTitle != "" || strings.Contains(raw, project.ID) {
		t.Errorf("a thread that they can't open: %s", raw)
	}
	if got, raw := read(f.adminTok); got.Service != nil || got.UsedMB != 0 || len(got.Sandboxes) != 0 {
		t.Errorf("an admin of the workspace reads %s", raw)
	}
	f.srv.cfg.OfficialGateway.OwnerUserID = f.admin.ID
	if got, raw := read(f.adminTok); got.Service == nil || got.Service.UsedMB != 2*size || got.Service.AllowedMB != 32768 || got.Service.BalanceMicros != 4_500_000 || len(got.Sandboxes) != 0 {
		t.Errorf("the operator reads %s", raw)
	}
}
