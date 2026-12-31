package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

func openAPITestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute) // all migrations, on a busy computer
	defer cancel()

	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("skipping postgres api integration test (unreachable at %s): %v", dsn, err)
	}
	t.Cleanup(func() { store.Close() })
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if err := store.SeedLocalDefaults(ctx); err != nil {
		t.Fatalf("SeedLocalDefaults failed: %v", err)
	}
	return store
}

func TestCaptainsCRUDFleetSummaryUsageAndBootstrap(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	gwRelay := gateway.NewRelay(gateway.Config{
		NodeHub:      hub,
		RelayBaseURL: "http://127.0.0.1:8618/gateway",
	})
	jobMgr := jobs.NewManager(jobs.Dependencies{
		Store:       store,
		Nodes:       hub,
		WorkspaceID: db.DefaultWorkspaceID,
	})
	defer jobMgr.Close()

	srv := NewServer(Dependencies{
		Config:  config.Load(),
		DB:      store,
		NodeHub: hub,
		Jobs:    jobMgr,
		Gateway: gwRelay,
	})
	router := srv.Router()

	// 1. POST /api/captains
	createBody := `{
		"title": "Ops Captain",
		"captainDescription": "Watches deployments and tests",
		"captainAvatar": {"kind": "emoji", "value": "🚀", "background": "#0f172a"},
		"harness": "claude-code",
		"modelKey": "claude-opus-5-5"
	}`
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/captains", bytes.NewBufferString(createBody)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/captains: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var capCard protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &capCard); err != nil {
		t.Fatalf("unmarshal captain card: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), capCard.ID) })

	if !capCard.IsCaptain || capCard.Title != "Ops Captain" || capCard.PermissionMode != "bypassPermissions" || capCard.CaptainAvatar == nil || capCard.CaptainAvatar.Value != "🚀" {
		t.Fatalf("unexpected created captain card: %+v", capCard)
	}

	// 2. PATCH /api/captains/{id}
	patchBody := `{"title": "Fleet Commander", "captainDescription": "Oversees all active sessions", "pinned": true}`
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPatch, "/api/captains/"+capCard.ID, bytes.NewBufferString(patchBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/captains/{id}: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var updatedCap protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &updatedCap); err != nil || updatedCap.Title != "Fleet Commander" || !updatedCap.Pinned {
		t.Fatalf("unexpected patched captain: %+v err=%v", updatedCap, err)
	}

	// 3. Create two crew threads (one via POST /api/threads with captainId, one recruited via POST /api/captains/{id}/crew)
	crew1, err := store.CreateThread(context.Background(), protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Crew Member A",
		Harness:     protocol.HarnessCodex,
		Status:      protocol.ThreadStatusRunning,
		CaptainID:   capCard.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread crew1: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew1.ID) })

	crew2, err := store.CreateThread(context.Background(), protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Crew Member B",
		Harness:     protocol.HarnessOpenCode,
		Status:      protocol.ThreadStatusAwaitingApproval,
	})
	if err != nil {
		t.Fatalf("CreateThread crew2: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew2.ID) })

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/captains/"+capCard.ID+"/crew", bytes.NewBufferString(`{"threadId":"`+crew2.ID+`"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/captains/{id}/crew: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. GET /api/captains/{id}/crew -> returns both recruited threads
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/captains/"+capCard.ID+"/crew", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/captains/{id}/crew: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var crew []protocol.Thread
	if err := json.Unmarshal(rec.Body.Bytes(), &crew); err != nil || len(crew) != 2 {
		t.Fatalf("expected 2 crew threads, got %d (err=%v)", len(crew), err)
	}

	// 5. GET /api/captains -> reflects live crewCount=2, openCrewCount=2, needsYou=true
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/captains", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/captains: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var captains []protocol.CaptainCard
	if err := json.Unmarshal(rec.Body.Bytes(), &captains); err != nil {
		t.Fatalf("unmarshal captains: %v", err)
	}
	var found *protocol.CaptainCard
	for i := range captains {
		if captains[i].ID == capCard.ID {
			found = &captains[i]
			break
		}
	}
	if found == nil || found.CrewCount != 2 || found.OpenCrewCount != 2 || !found.NeedsYou {
		t.Fatalf("expected captain card with crewCount=2 openCrewCount=2 needsYou=true, got %+v", found)
	}

	// 6. GET /api/fleet/summary -> reflects running/waiting/needsAttention across workspace
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fleet/summary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet/summary: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var summary protocol.FleetSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal fleet summary: %v", err)
	}
	if summary.TotalThreads < 3 || summary.WorkingCount < 1 || summary.WaitingCount < 1 || summary.NeedsAttentionCount < 1 {
		t.Fatalf("unexpected fleet summary counters: %+v", summary)
	}

	// 7. DELETE /api/captains/{id}/crew/{threadId} -> releases crew2
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/captains/"+capCard.ID+"/crew/"+crew2.ID, nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/captains/{id}/crew/{threadId}: status=%d body=%s", rec.Code, rec.Body.String())
	}
	released, _ := store.GetThread(context.Background(), crew2.ID)
	if released.CaptainID != "" {
		t.Fatalf("expected crew2 captainId cleared, got %q", released.CaptainID)
	}

	// 8. GET /api/usage?range=7d & GET /api/gateway/status & GET /api/jobs & GET /api/bootstrap
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage?range=7d&limit=20", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/usage: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var usage protocol.UsageAnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil || usage.Range != "7d" || len(usage.Daily) == 0 {
		t.Fatalf("unexpected GET /api/usage response: %+v err=%v", usage, err)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/gateway/status", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/gateway/status: status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/jobs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/jobs: status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/bootstrap", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/bootstrap: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var boot protocol.BootstrapResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("unmarshal bootstrap: %v", err)
	}
	if boot.GatewayStatus == nil || boot.GatewayStatus.Mode != "relay" || boot.Jobs == nil || len(boot.Captains) == 0 {
		t.Fatalf("expected bootstrap to include captains, jobs, and gatewayStatus, got: captains=%d jobs=%v gw=%+v",
			len(boot.Captains), boot.Jobs, boot.GatewayStatus)
	}
}

func TestThreadNeedsAttentionExcludesError(t *testing.T) {
	cases := []struct {
		status protocol.ThreadStatus
		want   bool
	}{
		{protocol.ThreadStatusAwaitingApproval, true},
		{protocol.ThreadStatusAwaitingQuestion, true},
		{protocol.ThreadStatusAwaitingPlan, true},
		{protocol.ThreadStatusError, false},
		{protocol.ThreadStatusRunning, false},
		{protocol.ThreadStatusIdle, false},
		{protocol.ThreadStatusArchived, false},
	}
	for _, tc := range cases {
		if got := threadNeedsAttention(tc.status); got != tc.want {
			t.Errorf("threadNeedsAttention(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
	if got := integrationStatus(protocol.ExternalConversation{}, protocol.ThreadStatusError, false); got == protocol.IntegrationStatusNeedsYou {
		t.Fatalf("errored integration thread must not produce status %q", got)
	}
}

func TestErroredThreadsDoNotCountAsNeedsYou(t *testing.T) {
	store := openAPITestDB(t)
	srv := NewServer(Dependencies{
		Config: config.Load(),
		DB:     store,
	})
	router := srv.Router()
	ctx := context.Background()

	// 1. Captain itself in error status with no crew: must not report NeedsYou.
	errCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Errored Captain",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusError,
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatalf("CreateThread errCap: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), errCap.ID) })

	// 2. Idle captain with an errored crew thread: must not report NeedsYou.
	idleCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Captain With Errored Crew",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatalf("CreateThread idleCap: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), idleCap.ID) })

	errCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Old Failed Crew",
		Harness:     protocol.HarnessCodex,
		Status:      protocol.ThreadStatusError,
		CaptainID:   idleCap.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread errCrew: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), errCrew.ID) })

	// 3. Workstream in error status: must not report NeedsYou.
	errWS, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Errored Workstream",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusError,
		IsCaptain:   true,
		CaptainKind: protocol.CaptainKindWorkstream,
	})
	if err != nil {
		t.Fatalf("CreateThread errWS: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), errWS.ID) })

	// 4. Idle captain with an actively awaiting_question crew thread: MUST report NeedsYou.
	waitingCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Captain With Waiting Crew",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusIdle,
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatalf("CreateThread waitingCap: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), waitingCap.ID) })

	waitingCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Question Crew",
		Harness:     protocol.HarnessClaudeCode,
		Status:      protocol.ThreadStatusAwaitingQuestion,
		CaptainID:   waitingCap.ID,
	})
	if err != nil {
		t.Fatalf("CreateThread waitingCrew: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), waitingCrew.ID) })

	// Verify GET /api/fleet/summary
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/fleet/summary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet/summary: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var summary protocol.FleetSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal fleet summary: %v", err)
	}
	if summary.NeedsAttentionCount != 1 || summary.WaitingCount != 1 {
		t.Fatalf("expected NeedsAttentionCount=1 WaitingCount=1, got %+v", summary)
	}

	threadByID := make(map[string]protocol.FleetThreadStatus, len(summary.Threads))
	for _, th := range summary.Threads {
		threadByID[th.ThreadID] = th
	}
	if threadByID[errCap.ID].NeedsAttention {
		t.Fatalf("errored captain should not have NeedsAttention=true")
	}
	if threadByID[errCrew.ID].NeedsAttention {
		t.Fatalf("errored crew thread should not have NeedsAttention=true")
	}
	if threadByID[errWS.ID].NeedsAttention {
		t.Fatalf("errored workstream should not have NeedsAttention=true")
	}
	if !threadByID[waitingCrew.ID].NeedsAttention {
		t.Fatalf("awaiting_question crew thread should have NeedsAttention=true")
	}

	capByID := make(map[string]protocol.CaptainCard, len(summary.Captains))
	for _, c := range summary.Captains {
		capByID[c.ID] = c
	}
	if capByID[errCap.ID].NeedsYou {
		t.Fatalf("errored captain card should have NeedsYou=false")
	}
	if capByID[idleCap.ID].NeedsYou {
		t.Fatalf("captain with only errored crew should have NeedsYou=false")
	}
	if capByID[errWS.ID].NeedsYou {
		t.Fatalf("errored workstream card should have NeedsYou=false")
	}
	if !capByID[waitingCap.ID].NeedsYou {
		t.Fatalf("captain with awaiting_question crew should have NeedsYou=true")
	}

	// Verify GET /api/threads/{id}/activity does not mark errored thread as NeedsYou.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+errCrew.ID+"/activity", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/threads/{id}/activity: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var act protocol.ThreadActivity
	if err := json.Unmarshal(rec.Body.Bytes(), &act); err != nil {
		t.Fatalf("unmarshal activity: %v", err)
	}
	if act.NeedsYou {
		t.Fatalf("errored thread activity should have NeedsYou=false, got %+v", act)
	}

	// Verify GET /api/threads/{id}/related does not mark errored crew as NeedsYou.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+idleCap.ID+"/related", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/threads/{id}/related: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rel protocol.RelatedThreads
	if err := json.Unmarshal(rec.Body.Bytes(), &rel); err != nil {
		t.Fatalf("unmarshal related: %v", err)
	}
	for _, item := range rel.Items {
		if item.ThreadID == errCrew.ID && item.NeedsYou {
			t.Fatalf("errored related thread should have NeedsYou=false, got %+v", item)
		}
	}
}
