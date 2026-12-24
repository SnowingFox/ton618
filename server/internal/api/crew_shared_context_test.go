package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// requestRunner hands out what each turn's agent gets and keeps the turn open.
type requestRunner struct {
	heldTurnRunner
	got chan harness.TurnRequest
}

func (r *requestRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, cb harness.Callbacks) (harness.ActiveTurn, error) {
	r.got <- req
	return &steeredTurn{heldTurn{release: r.release}, req.TurnID, cb.OnEvent}, nil
}

// steeredTurn says that it took a message, like the real agents do.
type steeredTurn struct {
	heldTurn
	turnID string
	emit   func(protocol.StreamEvent)
}

func (t *steeredTurn) SteerWithOptions(_ context.Context, in harness.SteerInput) (harness.SteerReceipt, error) {
	atts := append([]protocol.TurnAttachment(nil), in.Attachments...)
	for i := range atts {
		atts[i].DataURL = ""
	}
	t.emit(protocol.StreamEvent{Type: "turn_steered", TurnID: t.turnID, SteerID: in.SteerID, Text: in.Text, SteerText: in.Text, Attachments: atts})
	return harness.SteerReceipt{SteerID: in.SteerID, Status: "delivered"}, nil
}

const onePixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// TON-428, as it went wrong on public prod: a person pastes 50 kB of HTML with a picture while the captain works, and
// the captain's brief leaves most of it out. The crew must see that there is more, read it in full, and get files.
func TestCrewGetsWhatThePersonAskedFor(t *testing.T) {
	store := openAPITestDB(t)
	ctx := t.Context()
	base := t.TempDir()
	blobs, err := blobstore.NewLocalFS(filepath.Join(base, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	thread := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.WorkspaceID, th.TargetID, th.Cwd, th.Harness, th.TitleSource = db.DefaultWorkspaceID, db.DefaultLocalTargetID, base, protocol.HarnessClaudeCode, "user"
		th.CreatedByUserID = db.DefaultUserID
		th.Title += " " + uuid.NewString()[:6]
		out, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), out.ID) })
		return out
	}
	captain := thread(protocol.Thread{Title: "captain", IsCaptain: true, BotHome: filepath.Join(base, "home")})
	other := thread(protocol.Thread{Title: "other captain", IsCaptain: true, BotHome: filepath.Join(base, "home2")})

	runner := &requestRunner{heldTurnRunner: heldTurnRunner{release: make(chan struct{})}, got: make(chan harness.TurnRequest, 8)}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetBlobStore(blobs)
	t.Cleanup(func() {
		close(runner.release)
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	tokens := map[string]auth.Principal{}
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: store, NodeHub: hub, Coordinator: coord, BlobStore: blobs, Auth: fakeResolver{tokens: tokens}})
	router := srv.Router()
	do := func(token, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.168.5.2:1"
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	agentOf := func(threadID string) harness.TurnRequest {
		t.Helper()
		for deadline := time.After(10 * time.Second); ; {
			select {
			case req := <-runner.got:
				if req.ThreadID == threadID {
					return req
				}
			case <-deadline:
				t.Fatalf("no turn on %s", threadID)
			}
		}
	}

	// The captain works. The person's request arrives in the middle of that turn.
	first, err := coord.StartTurn(ctx, captain.ID, turn.StartTurnInput{Message: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	agentOf(captain.ID)
	html := "Align the panel with this HTML and picture 2\n\n" + strings.Repeat(`<div class="search">Search threads</div>`, 1300)
	image := protocol.TurnAttachment{ID: "shot", Kind: "image", Name: "image-6.png", MimeType: "image/png", DataURL: "data:image/png;base64," + onePixel}
	if err := func() error {
		pixel, _ := base64.StdEncoding.DecodeString(onePixel)
		key := blobstore.ContentKey("attachments/"+captain.WorkspaceID, sha256Hex(string(pixel)))
		if _, err := blobs.Put(ctx, key, bytes.NewReader(pixel)); err != nil {
			return err
		}
		row, err := store.CreateUploadedAttachment(ctx, protocol.UploadedAttachment{WorkspaceID: captain.WorkspaceID, BlobKey: key, Filename: image.Name, MimeType: image.MimeType, SizeBytes: int64(len(pixel)), SHA256: sha256Hex(string(pixel)), ThreadID: captain.ID})
		image.ID, image.BlobID, image.DataURL = row.ID, row.ID, ""
		return err
	}(); err != nil {
		t.Fatal(err)
	}
	if _, err := coord.SteerTurnFrom(ctx, captain.ID, html, []protocol.TurnAttachment{image}, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.drive.PutFile(ctx, drive.PutFileInput{WorkspaceID: captain.WorkspaceID, CaptainID: captain.ID, Path: "briefs/notes.md", Body: strings.NewReader("# Notes")}); err != nil {
		t.Fatal(err)
	}
	tokens["captain"] = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: captain.WorkspaceID, ThreadID: captain.ID, TurnID: first.ID}

	// `ton threads chat` shows the request in full; the turn is named by the message.
	var chat protocol.ThreadChat
	var asked protocol.ChatMessage
	waitDesktopFor(t, 5*time.Second, func() bool {
		rec := do("captain", http.MethodGet, "/api/threads/"+captain.ID+"/chat?from=person", nil)
		chat = protocol.ThreadChat{}
		if err := json.Unmarshal(rec.Body.Bytes(), &chat); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("chat: %d %v", rec.Code, err)
		}
		if len(chat.Messages) == 2 {
			asked = chat.Messages[1]
		}
		return asked.Ref != ""
	})
	if asked.Text != strings.TrimSpace(html) || len(asked.Attachments) != 1 || !strings.HasPrefix(asked.Ref, first.ID+"/") {
		t.Fatalf("the request in the chat: %d characters, %+v, ref %s", len(asked.Text), asked.Attachments, asked.Ref)
	}

	// The captain starts a crew with a poor brief, and hands over the message and a Drive file.
	rec := do("captain", http.MethodPost, "/api/threads", map[string]any{"title": "crew", "captainId": captain.ID, "initialMessage": "Only style the groups.",
		"quotes": []string{asked.Ref}, "drive": []string{"briefs/notes.md"}})
	var crew protocol.Thread
	if err := json.Unmarshal(rec.Body.Bytes(), &crew); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create crew: %d %s", rec.Code, rec.Body)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), crew.ID) })
	got := agentOf(crew.ID)
	for _, want := range []string{"## Shared context", "`" + captain.Code + "`", captain.ID, "--ref " + asked.Ref + "`", "1 image", "Align the panel with this HTML"} {
		if !strings.Contains(got.SystemInstructions, want) {
			t.Errorf("the crew's instructions lack %q", want)
		}
	}
	kinds := map[string]int{}
	for _, a := range got.Attachments {
		kinds[a.Kind]++
	}
	if kinds["quote"] != 1 || kinds["drive"] != 1 || !strings.Contains(got.Prompt, "Only style the groups.") {
		t.Errorf("attachments %v, prompt %.300s", kinds, got.Prompt)
	}
	turns, err := store.ListTurns(ctx, crew.ID)
	if err != nil || len(turns) != 1 || turns[0].Source == nil || turns[0].Source.TurnID != first.ID {
		t.Fatalf("the brief's source: %+v, %v", turns, err)
	}
	// What the prompt tells its agent to run works with its own token: the whole message with its picture, and the file.
	tokens["crew"] = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: crew.WorkspaceID, ThreadID: crew.ID, TurnID: turns[0].ID}
	for _, a := range turns[0].Attachments {
		ref := strings.SplitN(a.Ref, ":", 2)
		if a.Kind == "quote" {
			var one protocol.ThreadChat
			rec := do("crew", http.MethodGet, "/api/threads/"+ref[0]+"/chat?ref="+ref[1], nil)
			if err := json.Unmarshal(rec.Body.Bytes(), &one); err != nil || len(one.Messages) != 1 || one.Messages[0].Text != strings.TrimSpace(html) {
				t.Fatalf("the quoted message: %d, %d messages", rec.Code, len(one.Messages))
			}
			picture := do("crew", http.MethodGet, "/api/threads/"+ref[0]+"/attachments/"+one.Messages[0].Attachments[0].ID, nil)
			if got := base64.StdEncoding.EncodeToString(picture.Body.Bytes()); picture.Code != http.StatusOK || got != onePixel {
				t.Errorf("its picture: %d", picture.Code)
			}
			continue
		}
		id := strings.Split(ref[1], ":")
		var file protocol.SharedDriveFile
		rec := do("crew", http.MethodGet, "/api/drive/"+ref[0]+"/by-id/"+id[0]+"?v="+id[1], nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &file); err != nil || file.Path != "briefs/notes.md" {
			t.Fatalf("the Drive file: %d %s", rec.Code, rec.Body)
		}
	}

	// A crew that gets only a file, without a word, starts as well.
	rec = do("captain", http.MethodPost, "/api/threads", map[string]any{"title": "file only", "captainId": captain.ID, "drive": []string{"briefs/notes.md"}})
	var second protocol.Thread
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("create with a file only: %d %s", rec.Code, rec.Body)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), second.ID) })
	if got := agentOf(second.ID); len(got.Attachments) != 1 || got.Attachments[0].Kind != "drive" {
		t.Fatalf("it got %+v", got.Attachments)
	}

	// The crew reads the captain's chat with its own token, and mistakes are told, with nothing sent.
	if rec := do("crew", http.MethodGet, "/api/threads/"+captain.Code+"/chat?turn="+first.ID, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Search threads") {
		t.Errorf("the crew reads its captain's chat: %d", rec.Code)
	}
	for name, body := range map[string]map[string]any{
		"no such file":    {"message": "x", "drive": []string{"briefs/none.md"}},
		"no such message": {"message": "x", "quotes": []string{first.ID + "/none"}},
		"no such thread":  {"message": "x", "quotes": []string{"TH-999999:" + asked.Ref}},
	} {
		if rec := do("captain", http.MethodPost, "/api/threads/"+crew.ID+"/messages", body); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_share") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	// A crew that more people can see than its captain gets nothing of a private captain.
	private := other
	private.Visibility = "private"
	if _, err := store.UpdateThread(ctx, private); err != nil {
		t.Fatal(err)
	}
	open := thread(protocol.Thread{Title: "open crew", CaptainID: other.ID, Visibility: "workspace"})
	if _, ok := srv.sharedContextForCrew(ctx, open, "", nil); ok {
		t.Error("a workspace crew reads a private captain")
	}
	if got, ok := srv.sharedContextForCrew(ctx, crew, "", nil); !ok || len(got.Asked) != 2 || got.Asked[1].Ref != asked.Ref {
		t.Errorf("a later turn of the crew, not started by its captain: %v, %d messages", ok, len(got.Asked))
	}
}
