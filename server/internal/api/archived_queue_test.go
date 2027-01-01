package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ask sends a request as the captain's turn, or as a person in the app.
func (f *crewDispatch) ask(token, method, path string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	if token == "person" {
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// Whoever archives a thread hears how many messages still waited there, and the captain that sent them gets them back.
func TestArchivingSaysWhatWasNotDelivered(t *testing.T) {
	archive := map[string]bool{"archived": true}
	for name, tc := range map[string]struct {
		do      func(f *crewDispatch) *httptest.ResponseRecorder
		deleted bool // the captain, and with it who sent the messages
	}{
		"a person archives the crew thread": {do: func(f *crewDispatch) *httptest.ResponseRecorder {
			return f.ask("person", http.MethodPatch, "/api/threads/"+f.crew.ID, archive)
		}},
		"the captain releases it": {do: func(f *crewDispatch) *httptest.ResponseRecorder {
			return f.ask("ton_tt_lead", http.MethodDelete, "/api/captains/"+f.captain.ID+"/crew/"+f.crew.ID, nil)
		}},
		"the captain is turned into a thread": {do: func(f *crewDispatch) *httptest.ResponseRecorder {
			return f.ask("person", http.MethodPatch, "/api/captains/"+f.captain.ID, map[string]bool{"isCaptain": false})
		}},
		"the captain is deleted": {deleted: true, do: func(f *crewDispatch) *httptest.ResponseRecorder {
			return f.ask("person", http.MethodDelete, "/api/bots/"+f.captain.ID, nil)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCrewDispatch(t)
			ctx := t.Context()
			for _, text := range []string{"msg-one", "msg-two"} {
				if _, err := f.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: f.crew.ID, SenderUserID: db.DefaultUserID, Message: text,
					Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: f.captain.ID}}, f.crew.WorkspaceID); err != nil {
					t.Fatal(err)
				}
			}
			rec := tc.do(f)
			var out struct {
				ID                  string `json:"id"`
				UndeliveredMessages int    `json:"undeliveredMessages"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil || out.UndeliveredMessages != 2 {
				t.Fatalf("%d %s, want 2 messages that were not delivered", rec.Code, rec.Body)
			}
			th, err := f.store.GetThread(ctx, f.crew.ID)
			if err != nil || !th.Archived {
				t.Fatalf("the crew thread: archived %v, %v", th.Archived, err)
			}
			if q, err := f.store.ListThreadQueuedMessages(ctx, f.crew.ID); err != nil || len(q) != 0 {
				t.Errorf("still in the queue: %+v, %v", q, err)
			}
			var notes int
			if err := f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM thread_notes WHERE thread_id = $1 AND message LIKE '%' || $2 || '%' AND read_at IS NULL`, f.captain.ID, db.ReasonThreadArchived).Scan(&notes); err != nil {
				t.Fatal(err)
			}
			if want := map[bool]int{false: 2, true: 0}[tc.deleted]; notes != want {
				t.Errorf("the captain has %d notes, want %d", notes, want)
			}
		})
	}
}

// Without waiting messages the answers are as before.
func TestArchivingWithoutMessagesSaysNothing(t *testing.T) {
	f := newCrewDispatch(t)
	if rec := f.ask("person", http.MethodPatch, "/api/threads/"+f.crew.ID, map[string]bool{"archived": true}); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "undelivered") {
		t.Errorf("archive: %d %s", rec.Code, rec.Body)
	}
	if rec := f.ask("ton_tt_lead", http.MethodDelete, "/api/captains/"+f.captain.ID+"/crew/"+f.crew.ID, nil); rec.Code != http.StatusNoContent {
		t.Errorf("release: %d %s", rec.Code, rec.Body)
	}
}

// An archived captain reads nothing more. Its crew is not archived, so what waits there is still delivered.
func TestArchivingACaptainLeavesItsCrewAtWork(t *testing.T) {
	f := newCrewDispatch(t)
	ctx := t.Context()
	queue := func(to, from protocol.Thread, text string) {
		t.Helper()
		if _, err := f.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: to.ID, SenderUserID: db.DefaultUserID, Message: text,
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: from.ID}}, to.WorkspaceID); err != nil {
			t.Fatal(err)
		}
	}
	queue(f.captain, f.crew, "msg-report")
	queue(f.crew, f.captain, "msg-job")
	rec := f.ask("person", http.MethodPatch, "/api/captains/"+f.captain.ID, map[string]bool{"archived": true})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"undeliveredMessages":1`) {
		t.Fatalf("archive: %d %s", rec.Code, rec.Body)
	}
	f.coord.DrainThreadQueue(ctx, f.crew.ID)
	// The crew gets its job, and with it the report that came back.
	if req := f.next(f.crew); !strings.Contains(req.Prompt, "msg-job") || !strings.Contains(req.Prompt, "> msg-report") || strings.Count(req.Prompt, "msg-report") != 1 {
		t.Errorf("the crew was told %q", req.Prompt)
	}
	f.finish(f.crew)
}
