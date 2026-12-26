package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func countBlobFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk blob dir: %v", err)
	}
	return files
}

// turnTime is the most a captain's turn here may take. It runs several real shells for the captain's folder, which took
// up to 22 seconds on a busy computer.
const turnTime = 30 * time.Second

func TestDriveOwnerAutoSaveReuseBlobDedupeAndToggle(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobDir := t.TempDir()
	blobs, err := blobstore.NewLocalFS(blobDir)
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Drive Context WS", Slug: "drive-ctx-" + strings.ToLower(t.Name()), AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner@drvctx.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "member@drvctx.test", Name: "Member", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.AddWorkspaceMember(ctx, ws.ID, owner.ID, "owner")
	_ = store.AddWorkspaceMember(ctx, ws.ID, member.ID, "member")
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM uploaded_attachments WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, member.ID})
	})

	nodeID := "node-drvctx-" + ws.ID
	_, _ = store.UpsertNode(ctx, protocol.NodeInfo{
		ID: nodeID, WorkspaceID: ws.ID, Name: "Test Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline,
	})
	tgtID := "tgt-drvctx-" + ws.ID
	_, _ = store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID: tgtID, WorkspaceID: ws.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
	})

	captain, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgtID, Cwd: t.TempDir(), Title: "Main Captain", IsCaptain: true,
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-6",
		Visibility: "private", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	workstream, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgtID, Cwd: t.TempDir(), Title: "Launch Room", IsCaptain: true,
		CaptainKind: protocol.CaptainKindWorkstream,
		Harness:     protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-6",
		Visibility:  "private", CreatedByUserID: owner.ID, EditorUserIDs: []string{member.ID},
		BotConfig:   &protocol.BotConfig{ChatLayout: protocol.ChatLayoutChat, Workstream: &protocol.WorkstreamConfig{Goal: "Ship it"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	plainThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgtID, Cwd: t.TempDir(), Title: "Plain Thread", IsCaptain: false,
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-4-6",
		Visibility: "workspace", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	runner := &captureAttachmentRunner{done: make(chan harness.TurnRequest, 16)}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	hub := node.NewNodeHub(ws.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, ws.ID, t.TempDir(), t.TempDir()))
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetBlobStore(blobs)

	tokens := map[string]auth.Principal{
		"tok_owner":  {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_member": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: member.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		"ton_tt_cap": {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: owner.ID, ThreadID: captain.ID, TurnID: "tu-cap"},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config: cfg, DB: store, BlobStore: blobs, NodeHub: hub, Coordinator: coord,
		Auth: fakeResolver{tokens: tokens},
	}).Router()

	doReq := func(tok, method, u string, body io.Reader, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, u, body)
		req.Header.Set("Authorization", "Bearer "+tok)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	uploadAtt := func(tok, filename, mimeType string, data []byte) uploadAttachmentResponse {
		buf, ct := buildMultipartUpload(t, filename, mimeType, data, nil)
		rec := doReq(tok, http.MethodPost, "/api/attachments/upload", buf, ct)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", filename, rec.Code, rec.Body.String())
		}
		var out uploadAttachmentResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	sendTurn := func(tok, threadID, msg string, atts []protocol.TurnAttachment) protocol.TurnRecord {
		payload, _ := json.Marshal(map[string]any{"message": msg, "attachments": atts})
		rec := doReq(tok, http.MethodPost, "/api/threads/"+threadID+"/turns", bytes.NewReader(payload), "application/json")
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /threads/%s/turns: %d %s", threadID, rec.Code, rec.Body.String())
		}
		var tr protocol.TurnRecord
		if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
			t.Fatal(err)
		}
		select {
		case <-runner.done:
		case <-time.After(turnTime):
			t.Fatalf("timed out waiting for runner on thread %s", threadID)
		}
		ended, cancel := context.WithTimeout(ctx, turnTime)
		defer cancel()
		if err := coord.WaitThreadIdle(ended, threadID); err != nil { // the next message would wait in the queue
			t.Fatalf("the turn on thread %s does not end: %v", threadID, err)
		}
		return tr
	}

	todayPrefix := "owner/" + time.Now().UTC().Format("2006-01-02") + "/"

	// 1. Pasting an image + PDF into a personal Captain thread auto-saves to owner/YYYY-MM-DD/<name>
	//    and reuses the exact uploaded_attachments blob (NO second copy of the bytes).
	png1 := []byte("\x89PNG\r\n\x1a\nfirst-owner-screenshot")
	pdf1 := []byte("%PDF-1.4\nowner-brief-bytes\n%%EOF")
	upPNG1 := uploadAtt("tok_owner", "image.png", "image/png", png1)
	upPDF1 := uploadAtt("tok_owner", "brief.pdf", "application/pdf", pdf1)

	tr1 := sendTurn("tok_owner", captain.ID, "Please review these", []protocol.TurnAttachment{
		{ID: upPNG1.ID, BlobID: upPNG1.BlobID, Kind: "image", Name: "image.png", MimeType: "image/png", Size: &upPNG1.Size},
		{ID: upPDF1.ID, BlobID: upPDF1.BlobID, Kind: "file", Name: "brief.pdf", MimeType: "application/pdf", Size: &upPDF1.Size},
	})
	if len(tr1.Attachments) != 2 {
		t.Fatalf("expected 2 attachments on turn, got %+v", tr1.Attachments)
	}
	wantPNGPath := todayPrefix + "image.png"
	wantPDFPath := todayPrefix + "brief.pdf"
	if tr1.Attachments[0].DrivePath != wantPNGPath || !strings.Contains(tr1.Attachments[0].DataURL, "/attachments/") {
		t.Fatalf("image attachment should keep inline URL and get DrivePath=%q, got %+v", wantPNGPath, tr1.Attachments[0])
	}
	if tr1.Attachments[1].DrivePath != wantPDFPath {
		t.Fatalf("pdf attachment should get DrivePath=%q, got %+v", wantPDFPath, tr1.Attachments[1])
	}

	// Verify ZERO byte duplication: only the 2 attachment blobs exist in blobstore (none under drive/).
	storedBlobs := countBlobFiles(t, blobDir)
	if len(storedBlobs) != 2 {
		t.Fatalf("expected exactly 2 blobs on disk (reused, no copy), got %d: %v", len(storedBlobs), storedBlobs)
	}
	for _, b := range storedBlobs {
		if strings.HasPrefix(b, "drive/") {
			t.Fatalf("expected attachment blob reuse without copying under drive/, found %s", b)
		}
	}
	// Verify DB entry blob_key matches uploaded_attachments blob_key and GET serves exact bytes.
	attRow, err := store.GetUploadedAttachment(ctx, upPNG1.ID)
	if err != nil {
		t.Fatal(err)
	}
	drvEntry, err := store.GetDriveEntryByPath(ctx, captain.ID, wantPNGPath)
	if err != nil {
		t.Fatal(err)
	}
	if drvEntry.BlobKey != attRow.BlobKey {
		t.Fatalf("expected drive_entries.blob_key %q == uploaded_attachments.blob_key %q", drvEntry.BlobKey, attRow.BlobKey)
	}
	getDrv := doReq("tok_owner", http.MethodGet, "/api/drive/"+captain.ID+"/files/"+wantPNGPath, nil, "")
	if getDrv.Code != http.StatusOK || !bytes.Equal(getDrv.Body.Bytes(), png1) {
		t.Fatalf("GET auto-saved drive image: code=%d len=%d", getDrv.Code, getDrv.Body.Len())
	}

	// 2. SHA256 dedupe: pasting the exact same bytes again (even under a different filename!)
	//    reuses the existing owner/ Drive entry without creating a second entry.
	upPNG1Dup := uploadAtt("tok_owner", "renamed-copy.png", "image/png", png1)
	tr2 := sendTurn("tok_owner", captain.ID, "Same screenshot again", []protocol.TurnAttachment{
		{ID: upPNG1Dup.ID, BlobID: upPNG1Dup.BlobID, Kind: "image", Name: "renamed-copy.png", MimeType: "image/png", Size: &upPNG1Dup.Size},
	})
	if tr2.Attachments[0].DrivePath != wantPNGPath {
		t.Fatalf("expected sha256 dedupe to reuse %q, got %q", wantPNGPath, tr2.Attachments[0].DrivePath)
	}

	// 3. Same filename with DIFFERENT bytes on the same day disambiguates to image-2.png without clobbering.
	png2 := []byte("\x89PNG\r\n\x1a\nsecond-distinct-screenshot")
	upPNG2 := uploadAtt("tok_owner", "image.png", "image/png", png2)
	tr3 := sendTurn("tok_owner", captain.ID, "Another screenshot", []protocol.TurnAttachment{
		{ID: upPNG2.ID, BlobID: upPNG2.BlobID, Kind: "image", Name: "image.png", MimeType: "image/png", Size: &upPNG2.Size},
	})
	wantPNG2Path := todayPrefix + "image-2.png"
	if tr3.Attachments[0].DrivePath != wantPNG2Path {
		t.Fatalf("expected collision disambiguation %q, got %q", wantPNG2Path, tr3.Attachments[0].DrivePath)
	}
	if got := doReq("tok_owner", http.MethodGet, "/api/drive/"+captain.ID+"/files/"+wantPNGPath, nil, ""); !bytes.Equal(got.Body.Bytes(), png1) {
		t.Fatalf("first image was clobbered: got %q", got.Body.String())
	}
	if got := doReq("tok_owner", http.MethodGet, "/api/drive/"+captain.ID+"/files/"+wantPNG2Path, nil, ""); !bytes.Equal(got.Body.Bytes(), png2) {
		t.Fatalf("second image bytes mismatch: got %q", got.Body.String())
	}

	// 4. Deleting the Drive entry keeps the shared blob alive for the inline chat attachment!
	delDrv := doReq("tok_owner", http.MethodDelete, "/api/drive/"+captain.ID+"/files/"+wantPNG2Path, nil, "")
	if delDrv.Code != http.StatusOK {
		t.Fatalf("delete drive entry: %d %s", delDrv.Code, delDrv.Body.String())
	}
	getInline := doReq("tok_owner", http.MethodGet, "/api/attachments/"+upPNG2.ID, nil, "")
	if getInline.Code != http.StatusOK || !bytes.Equal(getInline.Body.Bytes(), png2) {
		t.Fatalf("inline chat attachment broke after Drive delete: %d", getInline.Code)
	}

	// 5. Captain settings toggle: turning autoSaveUploadsToDrive=false disables auto-save.
	patchOff := doReq("tok_owner", http.MethodPatch, "/api/captains/"+captain.ID,
		strings.NewReader(`{"botConfig":{"autoSaveUploadsToDrive":false}}`), "application/json")
	if patchOff.Code != http.StatusOK {
		t.Fatalf("PATCH captain toggle off: %d %s", patchOff.Code, patchOff.Body.String())
	}
	png3 := []byte("\x89PNG\r\n\x1a\nthird-when-disabled")
	upPNG3 := uploadAtt("tok_owner", "disabled.png", "image/png", png3)
	tr4 := sendTurn("tok_owner", captain.ID, "Toggle off", []protocol.TurnAttachment{
		{ID: upPNG3.ID, BlobID: upPNG3.BlobID, Kind: "image", Name: "disabled.png", MimeType: "image/png", Size: &upPNG3.Size},
	})
	if tr4.Attachments[0].DrivePath != "" {
		t.Fatalf("expected no DrivePath when toggle is off, got %q", tr4.Attachments[0].DrivePath)
	}
	if rec := doReq("tok_owner", http.MethodGet, "/api/drive/"+captain.ID+"/files/"+todayPrefix+"disabled.png", nil, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for file sent while toggle off, got %d", rec.Code)
	}

	// 6. Workstream thread auto-saves member uploads into the workstream's Drive.
	wsImg := []byte("\x89PNG\r\n\x1a\nworkstream-member-paste")
	upWS := uploadAtt("tok_member", "mockup.png", "image/png", wsImg)
	trWS := sendTurn("tok_member", workstream.ID, "Check this mockup", []protocol.TurnAttachment{
		{ID: upWS.ID, BlobID: upWS.BlobID, Kind: "image", Name: "mockup.png", MimeType: "image/png", Size: &upWS.Size},
	})
	wantWSPath := todayPrefix + "mockup.png"
	if trWS.Attachments[0].DrivePath != wantWSPath {
		t.Fatalf("workstream attachment should auto-save to %q, got %q", wantWSPath, trWS.Attachments[0].DrivePath)
	}
	if rec := doReq("tok_owner", http.MethodGet, "/api/drive/"+workstream.ID+"/files/"+wantWSPath, nil, ""); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), wsImg) {
		t.Fatalf("GET workstream owner upload: %d", rec.Code)
	}

	// 7. Non-captain thread does NOT auto-save to Drive and strips any client-spoofed drivePath.
	plainImg := []byte("\x89PNG\r\n\x1a\nplain-thread-img")
	upPlain := uploadAtt("tok_owner", "plain.png", "image/png", plainImg)
	trPlain := sendTurn("tok_owner", plainThread.ID, "Plain thread", []protocol.TurnAttachment{
		{ID: upPlain.ID, BlobID: upPlain.BlobID, Kind: "image", Name: "plain.png", MimeType: "image/png", Size: &upPlain.Size, DrivePath: "owner/2026-12-20/spoof.png"},
	})
	if trPlain.Attachments[0].DrivePath != "" {
		t.Fatalf("plain thread should not auto-save to Drive or accept spoofed drivePath, got %q", trPlain.Attachments[0].DrivePath)
	}

	// 8. Agent turn token sending to a captain does NOT auto-save into owner/.
	patchOn := doReq("tok_owner", http.MethodPatch, "/api/captains/"+captain.ID,
		strings.NewReader(`{"botConfig":{"autoSaveUploadsToDrive":true}}`), "application/json")
	if patchOn.Code != http.StatusOK {
		t.Fatalf("PATCH captain toggle on: %d %s", patchOn.Code, patchOn.Body.String())
	}
	agentImg := []byte("\x89PNG\r\n\x1a\nagent-turn-token-img")
	upAgent := uploadAtt("tok_owner", "agent.png", "image/png", agentImg)
	trAgent := sendTurn("ton_tt_cap", captain.ID, "Agent turn", []protocol.TurnAttachment{
		{ID: upAgent.ID, BlobID: upAgent.BlobID, Kind: "image", Name: "agent.png", MimeType: "image/png", Size: &upAgent.Size},
	})
	if trAgent.Attachments[0].DrivePath != "" {
		t.Fatalf("agent turn token should not auto-save to owner/, got %q", trAgent.Attachments[0].DrivePath)
	}

	// 9. POST /api/captains rejects another thread's bound attachment (403) and another user's draft
	//    attachment (400) before creating the captain, with zero Drive entries and zero hydrated turns.
	for _, tc := range []struct {
		name     string
		tok      string
		att      uploadAttachmentResponse
		wantCode int
	}{
		{"public-thread attachment", "tok_member", upPlain, http.StatusForbidden},
		{"other-user draft attachment", "tok_member", uploadAtt("tok_owner", "secret-draft.png", "image/png", []byte("\x89PNG\r\n\x1a\ndraft")), http.StatusBadRequest},
	} {
		t.Run("create-captain/"+tc.name, func(t *testing.T) {
			beforeReqs := len(runner.reqs)
			var beforeThreads int
			if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM threads WHERE workspace_id = $1`, ws.ID).Scan(&beforeThreads); err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(map[string]any{
				"name": "Stolen Cap", "targetId": tgtID, "initialMessage": "inspect",
				"attachments": []protocol.TurnAttachment{
					{ID: tc.att.ID, BlobID: tc.att.BlobID, Kind: "image", Name: tc.att.Name, MimeType: "image/png", Size: &tc.att.Size},
				},
			})
			rec := doReq(tc.tok, http.MethodPost, "/api/captains", bytes.NewReader(body), "application/json")
			if rec.Code != tc.wantCode {
				t.Fatalf("POST /api/captains (%s): got %d want %d (%s)", tc.name, rec.Code, tc.wantCode, rec.Body.String())
			}
			var afterThreads int
			if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM threads WHERE workspace_id = $1`, ws.ID).Scan(&afterThreads); err != nil {
				t.Fatal(err)
			}
			if afterThreads != beforeThreads {
				t.Fatalf("rejected POST /api/captains must not create a captain: before=%d after=%d", beforeThreads, afterThreads)
			}
			if len(runner.reqs) != beforeReqs {
				t.Fatalf("rejected POST /api/captains must not start/hydrate a turn")
			}
			var leaked int
			if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM drive_entries WHERE workspace_id = $1 AND sha256 = $2`, ws.ID, tc.att.SHA256).Scan(&leaked); err != nil {
				t.Fatal(err)
			}
			if leaked != 0 {
				t.Fatalf("rejected POST /api/captains leaked %d Drive entry(s) for sha256=%s", leaked, tc.att.SHA256)
			}
		})
	}
	// A legitimate own draft attachment on POST /api/captains succeeds, saves to owner/, and hydrates to harness.
	ownCapImg := []byte("\x89PNG\r\n\x1a\nown-create-captain-img")
	upOwnCap := uploadAtt("tok_owner", "kickoff.png", "image/png", ownCapImg)
	capBody, _ := json.Marshal(map[string]any{
		"name": "Kickoff Cap", "targetId": tgtID, "initialMessage": "start",
		"attachments": []protocol.TurnAttachment{
			{ID: upOwnCap.ID, BlobID: upOwnCap.BlobID, Kind: "image", Name: "kickoff.png", MimeType: "image/png", Size: &upOwnCap.Size},
		},
	})
	recCap := doReq("tok_owner", http.MethodPost, "/api/captains", bytes.NewReader(capBody), "application/json")
	if recCap.Code != http.StatusCreated {
		t.Fatalf("POST /api/captains with own draft: %d %s", recCap.Code, recCap.Body.String())
	}
	var newCap protocol.CaptainCard
	if err := json.Unmarshal(recCap.Body.Bytes(), &newCap); err != nil {
		t.Fatal(err)
	}
	var kickoffReq harness.TurnRequest
	select {
	case kickoffReq = <-runner.done:
	case <-time.After(turnTime):
		t.Fatal("timed out waiting for kickoff captain turn")
	}
	if len(kickoffReq.Attachments) != 1 {
		t.Fatalf("expected 1 hydrated attachment on kickoff turn, got %+v", kickoffReq.Attachments)
	}
	if decoded, err := harness.DecodeImageAttachment(kickoffReq.Attachments[0]); err != nil || !bytes.Equal(decoded.Bytes, ownCapImg) {
		t.Fatalf("kickoff turn attachment not hydrated with own image bytes: err=%v", err)
	}
	if kickoffReq.Attachments[0].DrivePath != todayPrefix+"kickoff.png" {
		t.Fatalf("expected kickoff attachment DrivePath=%q, got %q", todayPrefix+"kickoff.png", kickoffReq.Attachments[0].DrivePath)
	}
	if rec := doReq("tok_owner", http.MethodGet, "/api/drive/"+newCap.ID+"/files/"+todayPrefix+"kickoff.png", nil, ""); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), ownCapImg) {
		t.Fatalf("expected kickoff attachment auto-saved to new captain Drive, got %d", rec.Code)
	}
}

func TestDrivePrivateCaptainCrewAPIAccessAndPrivacy(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Private Drive WS", Slug: "priv-drv-" + strings.ToLower(t.Name()), AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner@privdrv.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	coEditor, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "coeditor@privdrv.test", Name: "CoEditor", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "outsider@privdrv.test", Name: "Outsider", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	_ = store.AddWorkspaceMember(ctx, ws.ID, owner.ID, "owner")
	_ = store.AddWorkspaceMember(ctx, ws.ID, coEditor.ID, "member")
	_ = store.AddWorkspaceMember(ctx, ws.ID, outsider.ID, "member")
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, coEditor.ID, outsider.ID})
	})

	privCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Private Captain",
		IsCaptain: true, Visibility: "private", CreatedByUserID: owner.ID, EditorUserIDs: []string{coEditor.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Crew 1: private crew owned by the same user -> ALLOWED to read & write privCap Drive.
	privCrewSameOwner, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Private Crew (owner)",
		CaptainID: privCap.ID, Visibility: "private", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Crew 2: private crew with subset editors (coEditor is also on privCap) -> ALLOWED.
	privCrewSubsetEditors, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Private Crew (subset)",
		CaptainID: privCap.ID, Visibility: "private", CreatedByUserID: owner.ID, EditorUserIDs: []string{coEditor.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Crew 3: workspace-visible crew under private captain -> FORBIDDEN (even if turn UserID == owner!).
	wsCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Workspace Crew (wider)",
		CaptainID: privCap.ID, Visibility: "workspace", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Crew 4: private crew with an extra editor who cannot read privCap -> FORBIDDEN.
	widerEditorCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Private Crew (extra editor)",
		CaptainID: privCap.ID, Visibility: "private", CreatedByUserID: owner.ID, EditorUserIDs: []string{outsider.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Crew 5: private crew owned by outsider (cannot read privCap) -> FORBIDDEN.
	outsiderCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Outsider Crew",
		CaptainID: privCap.ID, Visibility: "private", CreatedByUserID: outsider.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Unrelated workspace-visible thread -> FORBIDDEN from reading private captain Drive even with UserID=owner.
	unrelatedWSThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Public Thread",
		Visibility: "workspace", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	tokens := map[string]auth.Principal{
		"tok_owner":           {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_outsider":        {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: outsider.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		"tt_priv_owner":       {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: owner.ID, ThreadID: privCrewSameOwner.ID, TurnID: "tu-1"},
		"tt_priv_owner_empty": {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: "", ThreadID: privCrewSameOwner.ID, TurnID: "tu-2"},
		"tt_priv_subset":      {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: coEditor.ID, ThreadID: privCrewSubsetEditors.ID, TurnID: "tu-3"},
		"tt_ws_crew_as_owner": {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: owner.ID, ThreadID: wsCrew.ID, TurnID: "tu-4"},
		"tt_wider_ed":         {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: owner.ID, ThreadID: widerEditorCrew.ID, TurnID: "tu-5"},
		"tt_outsider_crew":    {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: outsider.ID, ThreadID: outsiderCrew.ID, TurnID: "tu-6"},
		"tt_unrelated_ws":     {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, UserID: owner.ID, ThreadID: unrelatedWSThread.ID, TurnID: "tu-7"},
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config: cfg, DB: store, BlobStore: blobs, Auth: fakeResolver{tokens: tokens},
	}).Router()

	do := func(tok, method, u string, body io.Reader, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, u, body)
		req.Header.Set("Authorization", "Bearer "+tok)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Owner seeds a private brief in privCap's Drive.
	secret := []byte("# Confidential brief\n")
	if rec := do("tok_owner", http.MethodPut, "/api/drive/"+privCap.ID+"/files/briefs/secret.md", bytes.NewReader(secret), "text/markdown"); rec.Code != http.StatusCreated {
		t.Fatalf("seed brief: %d %s", rec.Code, rec.Body.String())
	}

	// 1. Eligible private crew tokens CAN read & write privCap's Drive (same owner, empty UserID, or subset editors).
	for _, tc := range []struct {
		name string
		tok  string
		path string
	}{
		{"same-owner crew", "tt_priv_owner", "reports/from-owner-crew.md"},
		{"same-owner crew (empty UserID)", "tt_priv_owner_empty", "reports/from-owner-crew-2.md"},
		{"subset-editors crew", "tt_priv_subset", "reports/from-subset-crew.md"},
	} {
		t.Run("allow/"+tc.name, func(t *testing.T) {
			if rec := do(tc.tok, http.MethodGet, "/api/drive/"+privCap.ID+"/entries?recursive=1", nil, ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "briefs/secret.md") {
				t.Fatalf("GET entries: %d %s", rec.Code, rec.Body.String())
			}
			if rec := do(tc.tok, http.MethodGet, "/api/drive/"+privCap.ID+"/files/briefs/secret.md", nil, ""); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), secret) {
				t.Fatalf("GET brief: %d %q", rec.Code, rec.Body.String())
			}
			if rec := do(tc.tok, http.MethodPut, "/api/drive/"+privCap.ID+"/files/"+tc.path, strings.NewReader("deliverable"), "text/markdown"); rec.Code != http.StatusCreated {
				t.Fatalf("PUT deliverable: %d %s", rec.Code, rec.Body.String())
			}
			if rec := do(tc.tok, http.MethodDelete, "/api/drive/"+privCap.ID+"/files/"+tc.path, nil, ""); rec.Code != http.StatusOK {
				t.Fatalf("DELETE deliverable: %d %s", rec.Code, rec.Body.String())
			}
		})
	}

	// 2. Crew / threads whose visibility is wider than privCap MUST NOT read OR write privCap's Drive.
	for _, tc := range []struct {
		name     string
		tok      string
		wantRead int
		wantPut  int
	}{
		{"workspace crew (even with UserID=owner)", "tt_ws_crew_as_owner", http.StatusNotFound, http.StatusForbidden},
		{"crew with extra non-captain editor", "tt_wider_ed", http.StatusNotFound, http.StatusForbidden},
		{"crew owned by outsider", "tt_outsider_crew", http.StatusNotFound, http.StatusForbidden},
		{"unrelated workspace thread (UserID=owner)", "tt_unrelated_ws", http.StatusNotFound, http.StatusForbidden},
		{"human outsider", "tok_outsider", http.StatusNotFound, http.StatusNotFound},
	} {
		t.Run("deny/"+tc.name, func(t *testing.T) {
			if rec := do(tc.tok, http.MethodGet, "/api/drive/"+privCap.ID+"/entries", nil, ""); rec.Code != tc.wantRead {
				t.Fatalf("GET entries: got %d want %d (%s)", rec.Code, tc.wantRead, rec.Body.String())
			}
			if rec := do(tc.tok, http.MethodGet, "/api/drive/"+privCap.ID+"/files/briefs/secret.md", nil, ""); rec.Code != tc.wantRead {
				t.Fatalf("GET secret file: got %d want %d (%s)", rec.Code, tc.wantRead, rec.Body.String())
			}
			if rec := do(tc.tok, http.MethodPut, "/api/drive/"+privCap.ID+"/files/reports/hack.md", strings.NewReader("nope"), "text/markdown"); rec.Code != tc.wantPut {
				t.Fatalf("PUT file: got %d want %d (%s)", rec.Code, tc.wantPut, rec.Body.String())
			}
		})
	}
}
