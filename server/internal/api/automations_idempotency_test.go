package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestCreateAutomationIdempotencyIsolatedByActorAndVisibility verifies TON-280:
//   - Idempotency-Key lookups never leak another member's private captain automation;
//   - Another member cannot pre-squat an Idempotency-Key to hijack or block a private automation;
//   - Reusing the same Idempotency-Key for a different target returns 409 Conflict;
//   - Legacy unscoped request_id rows in DB are never returned to another user;
//   - Captain turn drafts are isolated from human Idempotency-Keys.
func TestCreateAutomationIdempotencyIsolatedByActorAndVisibility(t *testing.T) {
	f := newSharingFixture(t)
	svc := automations.NewService(f.store, f.srv.AutomationHooks(), automations.Options{Logf: func(string, ...any) {}})
	f.srv.SetAutomations(svc)

	creatorPrivateCap := f.thread("private", true)
	creatorOtherCap := f.thread("private", true)

	editorCap, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID:     f.teamWS.ID,
		TargetID:        "tgt-" + f.teamWS.ID,
		CreatedByUserID: f.editor.ID,
		Visibility:      "workspace",
		Title:           "Editor Captain",
		Harness:         protocol.HarnessClaudeCode,
		IsCaptain:       true,
	})
	if err != nil {
		t.Fatalf("create editor captain: %v", err)
	}

	// 1. Creator creates a private-captain automation with an Idempotency-Key.
	sharedKey := "idem-shared-" + randomHex(4)
	creatorPayload := map[string]any{
		"name":         "Secret Private Sweep",
		"instructions": "PRIVATE-SECRET-INSTRUCTIONS",
		"preflight":    "PRIVATE-PREFLIGHT",
		"captainId":    creatorPrivateCap.ID,
		"threadMode":   "single",
		"triggers":     []map[string]any{{"kind": "manual"}},
	}
	r1 := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", creatorPayload, map[string]string{"Idempotency-Key": sharedKey})
	if r1.Code != http.StatusCreated {
		t.Fatalf("creator create: %d %s", r1.Code, r1.Body)
	}
	var privAuto protocol.Automation
	if err := json.Unmarshal(r1.Body.Bytes(), &privAuto); err != nil {
		t.Fatalf("decode creator automation: %v", err)
	}

	// 2. Same user retrying with the same key and same target gets 200 OK with the same automation.
	rRetry := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", creatorPayload, map[string]string{"Idempotency-Key": sharedKey})
	if rRetry.Code != http.StatusOK {
		t.Fatalf("creator retry: want 200, got %d %s", rRetry.Code, rRetry.Body)
	}
	var retried protocol.Automation
	_ = json.Unmarshal(rRetry.Body.Bytes(), &retried)
	if retried.ID != privAuto.ID {
		t.Fatalf("creator retry returned %s, want %s", retried.ID, privAuto.ID)
	}

	// 3. Another workspace member (who cannot see creatorPrivateCap) sends the SAME Idempotency-Key.
	// Must NEVER receive creator's private automation (instructions/preflight/ID); gets own isolated row (201).
	editorPayload := map[string]any{
		"name":         "Editor Sweep",
		"instructions": "EDITOR-OWN-INSTRUCTIONS",
		"captainId":    editorCap.ID,
		"threadMode":   "single",
		"triggers":     []map[string]any{{"kind": "manual"}},
	}
	rEditor := f.doWith(f.editorTok, f.teamWS.ID, "POST", "/api/automations", editorPayload, map[string]string{"Idempotency-Key": sharedKey})
	if rEditor.Code != http.StatusCreated {
		t.Fatalf("editor with colliding key: want 201 isolated create, got %d %s", rEditor.Code, rEditor.Body)
	}
	var edAuto protocol.Automation
	_ = json.Unmarshal(rEditor.Body.Bytes(), &edAuto)
	if edAuto.ID == privAuto.ID || edAuto.Instructions == privAuto.Instructions || edAuto.CaptainID == creatorPrivateCap.ID {
		t.Fatalf("TON-280 LEAK: editor received creator's private automation: %+v", edAuto)
	}

	// 4. Pre-squatting defense: editor squats a predictable key FIRST; creator can still create with it.
	squatKey := "daily-standup-" + randomHex(4)
	rSquat := f.doWith(f.editorTok, f.teamWS.ID, "POST", "/api/automations", editorPayload, map[string]string{"Idempotency-Key": squatKey})
	if rSquat.Code != http.StatusCreated {
		t.Fatalf("editor squat create: %d %s", rSquat.Code, rSquat.Body)
	}
	rVictim := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", creatorPayload, map[string]string{"Idempotency-Key": squatKey})
	if rVictim.Code != http.StatusCreated {
		t.Fatalf("creator after editor pre-squat: want 201, got %d %s", rVictim.Code, rVictim.Body)
	}
	var victimAuto protocol.Automation
	_ = json.Unmarshal(rVictim.Body.Bytes(), &victimAuto)
	if victimAuto.CaptainID != creatorPrivateCap.ID || victimAuto.RunAs.UserID != f.creator.ID {
		t.Fatalf("creator got wrong automation after pre-squat: %+v", victimAuto)
	}

	// 5. Same user reusing their own Idempotency-Key for a DIFFERENT captain must 409 Conflict.
	otherTargetPayload := map[string]any{
		"name":         "Different Captain Sweep",
		"instructions": "Other instructions",
		"captainId":    creatorOtherCap.ID,
		"threadMode":   "single",
		"triggers":     []map[string]any{{"kind": "manual"}},
	}
	rMismatch := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", otherTargetPayload, map[string]string{"Idempotency-Key": sharedKey})
	if rMismatch.Code != http.StatusConflict {
		t.Fatalf("same user different captain with reused key: want 409, got %d %s", rMismatch.Code, rMismatch.Body)
	}

	// 6. Legacy unscoped request_id row in DB owned by creator on a private captain:
	// editor must NEVER receive it, while creator retrying on the same captain still hits it.
	legacyKey := "legacy-unscoped-" + randomHex(4)
	legacyID := uuid.NewString()
	_, err = f.store.Pool().Exec(f.ctx, `
		INSERT INTO automations (id, workspace_id, name, instructions, target_kind, captain_id, thread_mode,
			run_as_user_id, created_by_user_id, enabled, request_id)
		VALUES ($1, $2, 'Legacy Private', 'LEGACY-SECRET', 'captain', $3, 'single', $4, $4, TRUE, $5)
	`, legacyID, f.teamWS.ID, creatorPrivateCap.ID, f.creator.ID, legacyKey)
	if err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	rEdLegacy := f.doWith(f.editorTok, f.teamWS.ID, "POST", "/api/automations", editorPayload, map[string]string{"Idempotency-Key": legacyKey})
	if rEdLegacy.Code != http.StatusCreated {
		t.Fatalf("editor vs legacy key: want 201, got %d %s", rEdLegacy.Code, rEdLegacy.Body)
	}
	var edLeg protocol.Automation
	_ = json.Unmarshal(rEdLegacy.Body.Bytes(), &edLeg)
	if edLeg.ID == legacyID || edLeg.Instructions == "LEGACY-SECRET" {
		t.Fatalf("TON-280 LEAK: editor received legacy private automation: %+v", edLeg)
	}
	rCrLegacy := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", creatorPayload, map[string]string{"Idempotency-Key": legacyKey})
	if rCrLegacy.Code != http.StatusOK {
		t.Fatalf("creator retry legacy key: want 200, got %d %s", rCrLegacy.Code, rCrLegacy.Body)
	}
	var crLeg protocol.Automation
	_ = json.Unmarshal(rCrLegacy.Body.Bytes(), &crLeg)
	if crLeg.ID != legacyID {
		t.Fatalf("creator retry legacy key returned %s, want %s", crLeg.ID, legacyID)
	}

	// 7. Captain turn token draft vs human creator with same Idempotency-Key are isolated;
	// captain turn retrying its own draft gets 200 OK with the same draft.
	capTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, creatorPrivateCap.ID, "tu-idem-"+randomHex(3), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	draftKey := "draft-idem-" + randomHex(4)
	draftBody := map[string]any{
		"name":         "Drafted Sweep",
		"instructions": "Run checks",
		"threadMode":   "single",
		"triggers":     []map[string]any{{"kind": "manual"}},
	}
	rDraft1 := f.doWith(capTok, "", "POST", "/api/automations", draftBody, map[string]string{"Idempotency-Key": draftKey})
	if rDraft1.Code != http.StatusCreated {
		t.Fatalf("captain draft create: %d %s", rDraft1.Code, rDraft1.Body)
	}
	var d1 protocol.Automation
	_ = json.Unmarshal(rDraft1.Body.Bytes(), &d1)
	rDraft2 := f.doWith(capTok, "", "POST", "/api/automations", draftBody, map[string]string{"Idempotency-Key": draftKey})
	if rDraft2.Code != http.StatusOK {
		t.Fatalf("captain draft retry: want 200, got %d %s", rDraft2.Code, rDraft2.Body)
	}
	var d2 protocol.Automation
	_ = json.Unmarshal(rDraft2.Body.Bytes(), &d2)
	if d2.ID != d1.ID {
		t.Fatalf("captain draft retry returned %s, want %s", d2.ID, d1.ID)
	}
	// Human creator using the same key gets their own new human-created automation (not the pending draft).
	rHuman := f.doWith(f.creatorTok, f.teamWS.ID, "POST", "/api/automations", creatorPayload, map[string]string{"Idempotency-Key": draftKey})
	if rHuman.Code != http.StatusCreated {
		t.Fatalf("human with same key as captain draft: want 201, got %d %s", rHuman.Code, rHuman.Body)
	}
	var hAuto protocol.Automation
	_ = json.Unmarshal(rHuman.Body.Bytes(), &hAuto)
	if hAuto.ID == d1.ID {
		t.Fatalf("human received captain draft %s instead of creating own automation", d1.ID)
	}

	// 8. Visibility revoked after creation: editor creates automation on a shared captain, then loses
	// access to that captain and retries the key against editor's own captain -> 409 Conflict (never leaks).
	sharedCap := f.thread("workspace", true)
	if _, err := f.store.SetThreadEditors(f.ctx, sharedCap.ID, []string{f.editor.ID}); err != nil {
		t.Fatal(err)
	}
	revokedKey := "revoked-vis-" + randomHex(4)
	rEdShared := f.doWith(f.editorTok, f.teamWS.ID, "POST", "/api/automations", map[string]any{
		"name":         "Shared Sweep",
		"instructions": "Shared work",
		"captainId":    sharedCap.ID,
		"threadMode":   "single",
		"triggers":     []map[string]any{{"kind": "manual"}},
	}, map[string]string{"Idempotency-Key": revokedKey})
	if rEdShared.Code != http.StatusCreated {
		t.Fatalf("editor create on shared cap: %d %s", rEdShared.Code, rEdShared.Body)
	}
	// Creator makes sharedCap private and removes editor.
	sharedCap.Visibility = "private"
	if _, err := f.store.UpdateThread(f.ctx, sharedCap); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.SetThreadEditors(f.ctx, sharedCap.ID, nil); err != nil {
		t.Fatal(err)
	}
	rEdRetry := f.doWith(f.editorTok, f.teamWS.ID, "POST", "/api/automations", editorPayload, map[string]string{"Idempotency-Key": revokedKey})
	if rEdRetry.Code != http.StatusConflict {
		t.Fatalf("editor retry after losing captain visibility: want 409, got %d %s", rEdRetry.Code, rEdRetry.Body)
	}
}
