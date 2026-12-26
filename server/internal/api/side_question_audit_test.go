package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// TON-519: a side question starts an agent and leaves no turn. One entry says who asked and which program answers, never what.
func TestSideQuestionLeavesOneEntry(t *testing.T) {
	f := newSharingFixture(t)
	f.srv.coordinator.SetTurnTokenIssuer(f.authn)
	sink := &recordingAuditSink{}
	f.srv.telemetry = sink
	route, err := f.store.CreateProviderConfig(f.ctx, protocol.ProviderConfig{
		WorkspaceID: f.teamWS.ID, Name: "Shared", Kind: "openai", BaseURL: "https://llm.example/v1",
		APIKey: "sk-shared", RouteKind: protocol.RouteKindBYOK, Scope: "workspace", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	target, err := f.store.EnsureCloudTarget(f.ctx, f.teamWS.ID)
	if err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	th.TargetID, th.RouteID, th.HarnessSessionID = target.ID, route.ID, "sess-cloud-1"
	if _, err := f.store.UpdateThread(f.ctx, th); err != nil {
		t.Fatal(err)
	}
	f.srv.coordinator.SetPeerProxy(&stubCloudPeer{threadID: th.ID})
	entries := func() (out []telemetry.AuditEntry) {
		for _, e := range sink.snapshot() {
			if e.Action == "side_question.asked" {
				out = append(out, e)
			}
		}
		return out
	}
	path := "/api/threads/" + th.ID + "/btw"

	if rec := f.do(f.editorTok, f.teamWS.ID, "POST", path, map[string]string{"question": "PRIVATE words"}); rec.Code != http.StatusOK {
		t.Fatalf("ask: %d %s", rec.Code, rec.Body.String())
	}
	got := entries()
	if len(got) != 1 {
		t.Fatalf("%d entries, want 1: %+v", len(got), got)
	}
	if e := got[0]; e.ActorID != f.editor.ID || e.Resource != "thread:"+th.ID || e.WorkspaceID != f.teamWS.ID || e.Time.IsZero() || e.Detail["program"] != string(th.Harness) {
		t.Errorf("entry %+v", e)
	}
	if raw, _ := json.Marshal(got[0]); strings.Contains(string(raw), "PRIVATE") {
		t.Errorf("the question is in the entry: %s", raw)
	}

	// Nothing was asked: no entry.
	if rec := f.do(f.editorTok, f.teamWS.ID, "POST", path, map[string]string{"question": " "}); rec.Code != http.StatusBadRequest || len(entries()) != 1 {
		t.Errorf("empty question: %d, %d entries", rec.Code, len(entries()))
	}
}
