package api

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestWhoAmIReportsOperatorAndWorkspaceShape(t *testing.T) {
	f := newSharingFixture(t)
	// Make f.admin the server operator in JWT mode; everyone else is non-operator.
	f.srv.cfg.OfficialGateway.OwnerUserID = f.admin.ID

	// Create a 1-person personal workspace owned by f.creator.
	soloWS, err := f.store.CreateWorkspaceWithOwner(f.ctx, protocol.Workspace{
		Name: "Creator Personal", Slug: "creator-solo-" + randomHex(4), Kind: "personal",
	}, f.creator.ID)
	if err != nil {
		t.Fatal(err)
	}
	soloTok, _, _, err := f.authn.CreateSessionWithKind(f.ctx, soloWS.ID, f.creator.ID, "test", "web")
	if err != nil {
		t.Fatal(err)
	}

	readWho := func(tok, wsID string) WhoAmI {
		t.Helper()
		rec := f.do(tok, wsID, http.MethodGet, "/api/auth/whoami", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("whoami: %d %s", rec.Code, rec.Body)
		}
		var out WhoAmI
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	solo := readWho(soloTok, soloWS.ID)
	if solo.Operator || solo.Role != "owner" || solo.WorkspaceKind != "personal" || solo.WorkspaceMemberCount != 1 {
		t.Fatalf("1-person personal owner: %+v", solo)
	}

	// Non-operator team workspace admin (f.creator is owner of teamWS, which has multiple members).
	teamOwner := readWho(f.creatorTok, f.teamWS.ID)
	if teamOwner.Operator || teamOwner.Role != "owner" || teamOwner.WorkspaceKind != "team" || teamOwner.WorkspaceMemberCount < 2 {
		t.Fatalf("team workspace owner: %+v", teamOwner)
	}

	// Regular team member.
	teamMember := readWho(f.viewerTok, f.teamWS.ID)
	if teamMember.Operator || teamMember.Role != "member" || teamMember.WorkspaceKind != "team" {
		t.Fatalf("team member: %+v", teamMember)
	}

	// Server operator.
	op := readWho(f.adminTok, f.teamWS.ID)
	if !op.Operator || op.Role != "admin" {
		t.Fatalf("server operator: %+v", op)
	}
}

func TestAdminUsageOverviewAuthzAndAggregation(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.cfg.OfficialGateway.OwnerUserID = f.admin.ID

	// Create a second workspace (wsB) owned by f.outsider so we can test strict isolation and scope=all.
	wsB, err := f.store.CreateWorkspaceWithOwner(f.ctx, protocol.Workspace{
		Name: "Other Team", Slug: "other-team-" + randomHex(4), Kind: "team",
	}, f.outsider.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateTarget(f.ctx, protocol.ExecutionTarget{
		ID: "t-" + wsB.ID, WorkspaceID: wsB.ID, Name: "Local", Kind: protocol.TargetKindLocal,
		Status: protocol.TargetStatusOnline, DefaultCwd: "/tmp",
	}); err != nil {
		t.Fatal(err)
	}

	// Ensure users have distinct display names and identifiable emails that must never appear in responses.
	nameA, nameB, nameOut := "Alice Dev", "Bob Builder", "Charlie Outsider"
	if _, err := f.store.UpdateUserProfile(f.ctx, f.creator.ID, &nameA, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpdateUserProfile(f.ctx, f.editor.ID, &nameB, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.UpdateUserProfile(f.ctx, f.outsider.ID, &nameOut, nil); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	recent := now.Add(-3 * time.Hour)

	// Workspace A (f.teamWS): Alice has 2 completed turns (1 with recorded cost, 1 failed); Bob has 1 completed turn.
	thA := f.thread("workspace", false)
	addTurn := func(threadID, userID string, harness protocol.HarnessID, model string, status protocol.TurnStatus, errCode string, inTok, outTok int64, costUSD float64, at time.Time) {
		t.Helper()
		tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{
			ThreadID: threadID, UserID: userID, UserMessage: "secret prompt text should never leak",
			Harness: harness, ModelKey: model, Status: status, ErrorCode: errCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		mustExecAPI(t, f.store, `UPDATE turns SET created_at = $2, started_at = $2 WHERE id = $1`, tr.ID, at)
		if inTok > 0 || outTok > 0 || costUSD > 0 {
			if _, err := f.store.InsertTurnUsage(f.ctx, protocol.TurnUsage{
				TurnID: tr.ID, ThreadID: threadID, ModelKey: model,
				InputTokens: inTok, OutputTokens: outTok, TotalTokens: inTok + outTok, CostUSD: costUSD,
			}); err != nil {
				t.Fatal(err)
			}
			mustExecAPI(t, f.store, `UPDATE turn_usage SET created_at = $2 WHERE turn_id = $1`, tr.ID, at)
		}
	}

	addTurn(thA.ID, f.creator.ID, protocol.HarnessClaudeCode, "claude-opus-5-6", protocol.TurnStatusCompleted, "", 1000, 500, 1.25, recent)
	addTurn(thA.ID, f.creator.ID, protocol.HarnessClaudeCode, "claude-opus-5-6", protocol.TurnStatusFailed, "rate_limited", 0, 0, 0, recent.Add(time.Minute))
	addTurn(thA.ID, f.editor.ID, protocol.HarnessCodex, "gpt-6.3-astra", protocol.TurnStatusCompleted, "", 2000, 400, 0.75, recent.Add(2*time.Minute))

	// Cloud sandboxes in Workspace A: 1 running (4096 MB) owned by Alice, 1 paused (8192 MB) owned by Bob + metered time.
	sbxRun := "sbx_run_" + randomHex(4)
	sbxPause := "sbx_pause_" + randomHex(4)
	mustExecAPI(t, f.store, `
		INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id, state, vcpu, memory_mb, requested_at)
		VALUES
			($1, 'req_' || $1, $3, $4, 'thread', $6, 'running', 2, 4096, $7),
			($2, 'req_' || $2, $3, $5, 'thread', '', 'paused', 4, 8192, $7)
	`, sbxRun, sbxPause, f.teamWS.ID, f.creator.ID, f.editor.ID, thA.ID, recent)
	mustExecAPI(t, f.store, `
		INSERT INTO billing_ledger (idempotency_key, workspace_id, user_id, machine_id, thread_id, entry_type, source, amount_micros, quantity, created_at)
		VALUES ('idem_' || $3, $1, $2, $3, $4, 'sandbox_time', 'included_machine', 0, '{"seconds":600,"unitSeconds":1200,"costMicros":250000,"vcpu":2,"memoryMb":4096}'::jsonb, $5)
	`, f.teamWS.ID, f.creator.ID, sbxRun, thA.ID, recent)

	// Workspace B: Charlie has 1 completed turn and 1 running sandbox (2048 MB).
	thB, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: wsB.ID, TargetID: "t-" + wsB.ID, Title: "Other thread",
		Harness: protocol.HarnessOpenCode, CreatedByUserID: f.outsider.ID, Visibility: "workspace",
	})
	if err != nil {
		t.Fatal(err)
	}
	addTurn(thB.ID, f.outsider.ID, protocol.HarnessOpenCode, "deepseek-v4.1-flash", protocol.TurnStatusCompleted, "", 5000, 1000, 0.50, recent)
	sbxB := "sbx_b_" + randomHex(4)
	mustExecAPI(t, f.store, `
		INSERT INTO cloud_sandboxes (id, request_id, workspace_id, owner_user_id, kind, thread_id, state, vcpu, memory_mb, requested_at)
		VALUES ($1, 'req_' || $1, $2, $3, 'thread', $4, 'running', 1, 2048, $5)
	`, sbxB, wsB.ID, f.outsider.ID, thB.ID, recent)

	// 1. Authorization checks.
	if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?range=7d", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("regular member workspace overview: got %d, want 403", rec.Code)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?range=7d&scope=all", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("regular member scope=all: got %d, want 403", rec.Code)
	}
	// Non-operator workspace owner MUST get 403 operator_only for scope=all.
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?range=7d&scope=all", nil); rec.Code != http.StatusForbidden || codeOf(rec) != "operator_only" {
		t.Fatalf("non-operator admin scope=all: got %d %s, want 403 operator_only", rec.Code, rec.Body)
	}
	// Invalid params.
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?range=forever", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid range: got %d, want 400", rec.Code)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?scope=global", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid scope: got %d, want 400", rec.Code)
	}

	// 2. Workspace-scoped read by non-operator team owner: strictly isolated to f.teamWS.
	rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?range=7d&scope=workspace&tz=Asia/Singapore", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("workspace overview: %d %s", rec.Code, rec.Body)
	}
	rawWS := rec.Body.String()
	for _, forbidden := range []string{f.creator.Email, f.editor.Email, f.outsider.Email, "Charlie Outsider", "secret prompt text", "deepseek-v4.1-flash"} {
		if forbidden != "" && strings.Contains(rawWS, forbidden) {
			t.Errorf("workspace overview leaked %q: %s", forbidden, rawWS)
		}
	}
	var wsOv protocol.AdminUsageOverview
	if err := json.Unmarshal(rec.Body.Bytes(), &wsOv); err != nil {
		t.Fatal(err)
	}
	if wsOv.Scope != "workspace" || wsOv.TimeZone != "Asia/Singapore" {
		t.Fatalf("scope/tz: %+v", wsOv)
	}
	if wsOv.Totals.Turns != 3 || wsOv.Totals.CompletedTurns != 2 || wsOv.Totals.FailedTurns != 1 {
		t.Fatalf("ws turns: %+v", wsOv.Totals)
	}
	if wsOv.Totals.TotalTokens != 3900 || math.Abs(wsOv.Totals.ModelSpendUSD-2.0) > 1e-6 {
		t.Fatalf("ws tokens/spend: %+v", wsOv.Totals)
	}
	if wsOv.Totals.RunningSandboxes != 1 || wsOv.Totals.PausedSandboxes != 1 || wsOv.Totals.LiveMemoryMB != 4096 {
		t.Fatalf("ws live sandboxes: %+v", wsOv.Totals)
	}
	if math.Abs(wsOv.Totals.CloudMinutes-10.0) > 0.1 || math.Abs(wsOv.Totals.CloudCostUSD-0.25) > 1e-4 {
		t.Fatalf("ws cloud metered: %+v", wsOv.Totals)
	}
	if wsOv.Totals.ActiveUsers != 2 || len(wsOv.People) != 2 || wsOv.People[0].Name != "Alice Dev" {
		t.Fatalf("ws people: %+v", wsOv.People)
	}
	if len(wsOv.Errors) != 1 || wsOv.Errors[0].Code != "rate_limited" || wsOv.Errors[0].Count != 1 {
		t.Fatalf("ws errors: %+v", wsOv.Errors)
	}
	if len(wsOv.ByModel) != 2 || len(wsOv.ByHarness) != 2 {
		t.Fatalf("ws breakdowns: models=%+v harnesses=%+v", wsOv.ByModel, wsOv.ByHarness)
	}

	// 3. Platform-wide read by server operator (scope=all) + invalid tz falls back to UTC.
	rec = f.do(f.adminTok, f.teamWS.ID, http.MethodGet, "/api/admin/usage-overview?range=7d&scope=all&tz=Mars/Olympus", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator scope=all: %d %s", rec.Code, rec.Body)
	}
	rawAll := rec.Body.String()
	for _, email := range []string{f.creator.Email, f.editor.Email, f.outsider.Email} {
		if email != "" && strings.Contains(rawAll, email) {
			t.Errorf("scope=all leaked email %q", email)
		}
	}
	var allOv protocol.AdminUsageOverview
	if err := json.Unmarshal(rec.Body.Bytes(), &allOv); err != nil {
		t.Fatal(err)
	}
	if allOv.Scope != "all" || allOv.TimeZone != "UTC" {
		t.Fatalf("all scope/tz: %+v", allOv)
	}
	if allOv.Totals.Turns != 4 || allOv.Totals.CompletedTurns != 3 || allOv.Totals.FailedTurns != 1 {
		t.Fatalf("all turns: %+v", allOv.Totals)
	}
	if allOv.Totals.TotalTokens != 9900 || math.Abs(allOv.Totals.ModelSpendUSD-2.5) > 1e-6 {
		t.Fatalf("all tokens/spend: %+v", allOv.Totals)
	}
	if allOv.Totals.RunningSandboxes != 2 || allOv.Totals.PausedSandboxes != 1 || allOv.Totals.LiveMemoryMB != 6144 {
		t.Fatalf("all live sandboxes: %+v", allOv.Totals)
	}
	if allOv.Totals.ActiveUsers != 3 || allOv.Totals.ActiveWorkspaces < 2 || len(allOv.People) != 3 {
		t.Fatalf("all users/workspaces: totals=%+v people=%+v", allOv.Totals, allOv.People)
	}
	if len(allOv.ByHarness) != 3 || len(allOv.ByModel) != 3 {
		t.Fatalf("all breakdowns: models=%+v harnesses=%+v", allOv.ByModel, allOv.ByHarness)
	}
}
