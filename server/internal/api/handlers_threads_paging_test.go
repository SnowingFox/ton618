package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestThreadPagingAndAttachmentEndpoints(t *testing.T) {
	store := openAPITestDB(t)
	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()
	ctx := context.Background()

	thr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Cwd:         "/tmp/api-paging-test",
		Title:       "API Paging Test",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-opus-4-6",
		RouteID:     "magpie",
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	pngBytes := append([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), bytes.Repeat([]byte("A"), 4200)...)
	pngDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	svgBytes := append([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script>`), bytes.Repeat([]byte(" "), 4200)...)
	svgDataURL := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(svgBytes)

	htmlDataURL := "data:text/html;base64," + base64.StdEncoding.EncodeToString([]byte("<html><script>alert(1)</script></html>"))

	var seq int64
	for i := 1; i <= 5; i++ {
		var atts []protocol.TurnAttachment
		if i == 5 {
			atts = []protocol.TurnAttachment{
				{ID: "att-png", Kind: "image", Name: "shot.png", MimeType: "image/png", DataURL: pngDataURL},
				{ID: "att-svg", Kind: "image", Name: "xss.svg", MimeType: "image/svg+xml", DataURL: svgDataURL},
				{ID: "att-html", Kind: "image", Name: "bad.html", MimeType: "text/html", DataURL: htmlDataURL},
			}
		}
		turnRec, err := store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID:    thr.ID,
			UserMessage: fmt.Sprintf("msg-%d", i),
			Attachments: atts,
			Harness:     protocol.HarnessClaudeCode,
			ModelKey:    "claude-opus-4-6",
			RouteID:     "magpie",
			Status:      protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatalf("CreateTurn %d: %v", i, err)
		}
		seq++
		if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{
			ID:       fmt.Sprintf("api-blk-%s", turnRec.ID),
			ThreadID: thr.ID,
			TurnID:   turnRec.ID,
			Kind:     protocol.BlockKindText,
			Seq:      seq,
			Content:  fmt.Sprintf("answer-%d", i),
		}); err != nil {
			t.Fatalf("UpsertBlock %d: %v", i, err)
		}
		if i == 5 {
			seq++
			if _, err := store.UpsertBlock(ctx, protocol.ChatBlock{
				ID:       fmt.Sprintf("api-task-%s", turnRec.ID),
				ThreadID: thr.ID,
				TurnID:   turnRec.ID,
				Kind:     protocol.BlockKindTask,
				Seq:      seq,
				Task: &protocol.BackgroundTask{
					ID:       "api-task-1",
					TaskID:   "api-task-1",
					ThreadID: thr.ID,
					TurnID:   turnRec.ID,
					Kind:     protocol.BackgroundTaskShell,
					Title:    "build",
					Status:   protocol.BackgroundTaskCompleted,
				},
			}); err != nil {
				t.Fatalf("UpsertBlock task: %v", err)
			}
		}
		if _, err := store.InsertTurnUsage(ctx, protocol.TurnUsage{
			TurnID:       turnRec.ID,
			ThreadID:     thr.ID,
			ModelKey:     "claude-opus-4-6",
			InputTokens:  1000,
			OutputTokens: 500,
			TotalTokens:  1500,
			CostUSD:      0.20,
		}); err != nil {
			t.Fatalf("InsertTurnUsage %d: %v", i, err)
		}
	}

	// 1. GET /api/threads/{id}?limitTurns=2&compactAttachments=1
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s?limitTurns=2&compactAttachments=1", thr.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET thread window status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail protocol.ThreadDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode thread detail: %v", err)
	}
	if len(detail.Turns) != 2 || detail.TotalTurns != 5 || !detail.HasMoreTurns || detail.OldestTurnIndex != 4 {
		t.Fatalf("unexpected detail window meta: turns=%d total=%d hasMore=%v oldest=%d",
			len(detail.Turns), detail.TotalTurns, detail.HasMoreTurns, detail.OldestTurnIndex)
	}
	if detail.UsageTotals == nil || detail.UsageTotals.TotalTokens != 7500 || detail.UsageTotals.TurnCount != 5 {
		t.Fatalf("expected full 5-turn usage totals (7500 tokens), got %+v", detail.UsageTotals)
	}
	// The top-level tasks list repeats the task blocks; it is opt-in.
	if len(detail.Tasks) != 0 {
		t.Fatalf("expected no top-level tasks without includeTasks, got %d", len(detail.Tasks))
	}
	sawTaskBlock := false
	for _, b := range detail.Blocks {
		if b.Kind == protocol.BlockKindTask && b.Task != nil && b.Task.TaskID == "api-task-1" {
			sawTaskBlock = true
		}
	}
	if !sawTaskBlock {
		t.Fatalf("expected the task block in the window")
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s?limitTurns=2&includeTasks=1", thr.ID), nil))
	var withTasks protocol.ThreadDetail
	if err := json.Unmarshal(rec.Body.Bytes(), &withTasks); err != nil {
		t.Fatalf("decode thread detail with tasks: %v", err)
	}
	if len(withTasks.Tasks) != 1 || withTasks.Tasks[0].TaskID != "api-task-1" {
		t.Fatalf("expected one top-level task with includeTasks=1, got %+v", withTasks.Tasks)
	}

	wantAttURL := fmt.Sprintf("/api/threads/%s/attachments/att-png", thr.ID)
	if len(detail.Turns[1].Attachments) < 1 || detail.Turns[1].Attachments[0].DataURL != wantAttURL {
		t.Fatalf("expected compacted attachment URL %q, got %+v", wantAttURL, detail.Turns[1].Attachments)
	}

	// A caller that names no choice gets the address too; only compactAttachments=0 asks for the bytes in the answer.
	for query, want := range map[string]string{"": wantAttURL, "?limitTurns=2": wantAttURL, "?compactAttachments=0": pngDataURL} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+thr.ID+query, nil))
		var d protocol.ThreadDetail
		if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		if got := d.Turns[len(d.Turns)-1].Attachments[0].DataURL; got != want {
			t.Errorf("%q: the picture is %.60q, want %.60q", query, got, want)
		}
	}

	// 2. GET /api/threads/{id}/history?beforeTurnIndex=4&limit=2&compactAttachments=1
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s/history?beforeTurnIndex=4&limit=2&compactAttachments=1", thr.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET thread history status=%d body=%s", rec.Code, rec.Body.String())
	}
	var page protocol.ThreadHistoryPage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode history page: %v", err)
	}
	if len(page.Turns) != 2 || page.Turns[0].TurnIndex != 2 || page.Turns[1].TurnIndex != 3 || !page.HasMoreTurns || page.OldestTurnIndex != 2 || page.TotalTurns != 5 {
		t.Fatalf("unexpected history page: %+v", page)
	}

	// Missing beforeTurnIndex -> 400
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s/history", thr.ID), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing beforeTurnIndex, got %d", rec.Code)
	}

	// 3. GET /api/threads/{id}/attachments/att-png -> decodes raw PNG bytes with safe headers
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, wantAttURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET png attachment status=%d body=%s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if nosniff := rec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", nosniff)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Fatalf("Cache-Control = %q, want private, max-age=31536000, immutable", cc)
	}
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("decoded png bytes mismatch: got %d bytes, want %d bytes", rec.Body.Len(), len(pngBytes))
	}

	// 4. Reject SVG and non-image MIME types with 415 for XSS safety
	for _, badID := range []string{"att-svg", "att-html"} {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s/attachments/%s", thr.ID, badID), nil))
		if rec.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("GET %s status=%d, want 415 (body=%s)", badID, rec.Code, rec.Body.String())
		}
	}

	// 5. Unknown attachment -> 404
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s/attachments/does-not-exist", thr.ID), nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET missing attachment status=%d, want 404", rec.Code)
	}

	// 6. Verify TurnTokenMayCall allows GET history and GET attachments
	sc := TurnScope{ThreadID: thr.ID}
	if !TurnTokenMayCall(http.MethodGet, fmt.Sprintf("/api/threads/%s/history", thr.ID), sc) {
		t.Fatalf("expected TurnTokenMayCall to allow GET /api/threads/{id}/history")
	}
	if !TurnTokenMayCall(http.MethodGet, wantAttURL, sc) {
		t.Fatalf("expected TurnTokenMayCall to allow GET /api/threads/{id}/attachments/{attachmentId}")
	}
}
