package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestFlowsAPI(t *testing.T) {
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{Config: cfg, DB: store})
	router := srv.Router()
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	mk := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: title,
			Harness: protocol.HarnessClaudeCode, IsCaptain: captain, CaptainID: captainID,
		})
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	atlas := mk("Atlas "+suffix, true, "")
	crew := mk("Crew "+suffix, false, atlas.ID)
	other := mk("Nova "+suffix, true, "")
	stranger := mk("Nova crew "+suffix, false, other.ID)

	do := func(method, path, acting string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:5555"
		if acting != "" {
			req.Header.Set(ActingThreadHeader, acting)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// The captain draws a flow; the captain id comes from the acting thread.
	rec := do("POST", "/api/flows", atlas.ID, protocol.CreateFlowRequest{
		Title:   "Safari login fix",
		Request: "Fix the Safari redirect",
		Steps: []protocol.FlowStepSpec{
			{Key: "repro", Title: "Reproduce"},
			{Key: "fix", Title: "Restore return URL", After: []string{"repro"}, Thread: crew.Code},
			{Key: "land", Title: "Land", After: []string{"fix"}},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var flow protocol.Flow
	_ = json.Unmarshal(rec.Body.Bytes(), &flow)
	t.Cleanup(func() { _ = store.DeleteFlow(context.Background(), flow.ID) })
	if flow.CaptainID != atlas.ID || len(flow.Steps) != 3 || flow.Request.Text != "Fix the Safari redirect" ||
		flow.CreatedByKind != protocol.IssueActorBot {
		t.Fatalf("created = %+v", flow)
	}

	// Crew may not reshape the plan: they propose, the captain accepts.
	if rec := do("POST", "/api/flows/"+flow.Code+"/steps", crew.ID, protocol.AddFlowStepRequest{
		FlowStepSpec: protocol.FlowStepSpec{Key: "private", Title: "Private browsing", After: []string{"repro"}},
	}); rec.Code != http.StatusForbidden || !bytes.Contains(rec.Body.Bytes(), []byte("ton flows propose")) {
		t.Fatalf("crew add step: %d %s (want 403 with a propose hint)", rec.Code, rec.Body)
	}
	rec = do("POST", "/api/flows/"+flow.Code+"/proposals", crew.ID, protocol.CreateFlowProposalRequest{
		Kind: "add", Summary: "Also check private browsing",
		Spec: &protocol.ApplyFlowSpecRequest{Steps: []protocol.FlowStepSpec{
			{Key: "private", Title: "Private browsing", After: []string{"repro"}},
			{Key: "land", After: []string{"fix", "private"}},
		}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("crew propose: %d %s", rec.Code, rec.Body)
	}
	var prop protocol.FlowProposal
	_ = json.Unmarshal(rec.Body.Bytes(), &prop)
	if rec := do("POST", "/api/flows/"+flow.Code+"/proposals/"+prop.ID+"/accept", crew.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("crew accepting its own proposal: %d, want 403", rec.Code)
	}
	if rec := do("POST", "/api/flows/"+flow.Code+"/proposals/"+prop.ID+"/accept", atlas.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("captain accept: %d %s", rec.Code, rec.Body)
	}
	// Crew may note progress on their own step only.
	note := "needs a test account"
	if rec := do("PATCH", "/api/flows/"+flow.Code+"/steps/fix", crew.ID, protocol.UpdateFlowStepRequest{Note: &note}); rec.Code != http.StatusOK {
		t.Fatalf("crew note on own step: %d %s", rec.Code, rec.Body)
	}
	status := "needs_you"
	if rec := do("PATCH", "/api/flows/"+flow.Code+"/steps/fix", crew.ID, protocol.UpdateFlowStepRequest{Status: &status}); rec.Code != http.StatusForbidden {
		t.Fatalf("crew status on own step: %d, want 403", rec.Code)
	}
	if rec := do("PATCH", "/api/flows/"+flow.Code+"/steps/private", atlas.ID, protocol.UpdateFlowStepRequest{Status: &status, Note: &note}); rec.Code != http.StatusOK {
		t.Fatalf("captain patch step: %d %s", rec.Code, rec.Body)
	}
	// Another captain's crew may not.
	if rec := do("PATCH", "/api/flows/"+flow.Code+"/steps/private", stranger.ID, protocol.UpdateFlowStepRequest{Note: &note}); rec.Code != http.StatusForbidden {
		t.Fatalf("stranger patch: %d, want 403", rec.Code)
	}
	// Cycles are 400 with a readable message.
	after := []string{"land"}
	if rec := do("PATCH", "/api/flows/"+flow.Code+"/steps/repro", atlas.ID, protocol.UpdateFlowStepRequest{After: &after}); rec.Code != http.StatusBadRequest {
		t.Fatalf("cycle: %d %s", rec.Code, rec.Body)
	}
	// Unknown step is 404.
	if rec := do("PATCH", "/api/flows/"+flow.Code+"/steps/nope", atlas.ID, protocol.UpdateFlowStepRequest{Note: &note}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown step: %d", rec.Code)
	}

	// List by captain and detail with events.
	rec = do("GET", "/api/flows?captainId="+atlas.Code+"&state=active", "", nil)
	var list []protocol.Flow
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if rec.Code != http.StatusOK || len(list) != 1 || list[0].Progress.NeedsYou != 1 || list[0].Progress.InProgress != 1 {
		t.Fatalf("list: %d %+v", rec.Code, list)
	}
	rec = do("GET", "/api/flows/"+flow.Code, "", nil)
	var detail protocol.FlowDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if rec.Code != http.StatusOK || len(detail.Events) < 4 {
		t.Fatalf("detail: %d events=%d", rec.Code, len(detail.Events))
	}

	// Crew spawned with --flow/--step links to that step.
	rec = do("POST", "/api/threads", atlas.ID, map[string]any{
		"targetId": db.DefaultLocalTargetID, "title": "Land it " + suffix, "captainId": atlas.ID,
		"harness": "claude-code", "flowId": flow.Code, "flowStep": "land",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("spawn crew: %d %s", rec.Code, rec.Body)
	}
	var spawned protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &spawned)
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), spawned.ID) })
	got, _ := store.GetFlow(ctx, db.DefaultWorkspaceID, flow.ID)
	for _, st := range got.Steps {
		if st.Key == "land" && (st.Thread == nil || st.Thread.ID != spawned.ID) {
			t.Fatalf("land not linked to spawned crew: %+v", st)
		}
	}

	// Agents close but never delete; the owner may delete.
	if rec := do("DELETE", "/api/flows/"+flow.Code, atlas.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("agent delete: %d, want 403", rec.Code)
	}
	closed := "done"
	if rec := do("PATCH", "/api/flows/"+flow.Code, atlas.ID, protocol.UpdateFlowRequest{State: &closed}); rec.Code != http.StatusOK {
		t.Fatalf("close: %d %s", rec.Code, rec.Body)
	}
	if rec := do("DELETE", "/api/flows/"+flow.Code, "", nil); rec.Code != http.StatusNoContent {
		t.Fatalf("owner delete: %d %s", rec.Code, rec.Body)
	}
}

func TestTurnTokenFlowsAllowlist(t *testing.T) {
	sc := TurnScope{ThreadID: "t1"}
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/api/flows", true},
		{"GET", "/api/flows/FL-3", true},
		{"GET", "/api/flows/FL-3/events", true},
		{"POST", "/api/flows", true},
		{"PATCH", "/api/flows/FL-3", true},
		{"PUT", "/api/flows/FL-3/spec", true},
		{"POST", "/api/flows/FL-3/steps", true},
		{"PATCH", "/api/flows/FL-3/steps/fix", true},
		{"DELETE", "/api/flows/FL-3/steps/fix", true},
		{"DELETE", "/api/flows/FL-3", false},
	} {
		if got := TurnTokenMayCall(c.method, c.path, sc); got != c.want {
			t.Errorf("%s %s = %v, want %v", c.method, c.path, got, c.want)
		}
	}
}

func TestRequestQuote(t *testing.T) {
	in := "[via lark · conversation c1 · from Mina · DM]\n  修复 Safari\n登录后  丢失回跳地址  "
	if got := requestQuote(in); got != "修复 Safari 登录后 丢失回跳地址" {
		t.Fatalf("requestQuote = %q", got)
	}
}
