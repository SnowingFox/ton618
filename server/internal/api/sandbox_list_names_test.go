package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// namesThread reports whether an answer about a sandbox tells which thread it belongs to, or what its work is called.
func namesThread(raw string, th protocol.Thread) bool {
	return strings.Contains(raw, th.ID) || strings.Contains(raw, th.Title) || strings.Contains(raw, `"`+th.Code+`"`) || strings.Contains(raw, "work-of-"+th.Code)
}

// Only people who can open a thread learn from its sandbox which thread it is. Admins still see whose it is, that it runs,
// how big it is and what it costs, and can end it.
func TestSandboxNamesItsThreadToWhoCanOpenIt(t *testing.T) {
	f := newSharingFixture(t)
	shared, private, sharedBox, privateBox := usedSandboxes(t, f)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	for box, th := range map[string]protocol.Thread{sharedBox: shared, privateBox: private} {
		exec(`UPDATE cloud_sandboxes SET error = $2, state_reason = 'not_pushed', save_failed_at = NOW(), save_failures = 1 WHERE id = $1`, box, "Not pushed: work-of-"+th.Code)
		if err := f.store.AppendCloudSandboxEvent(f.ctx, db.CloudEventRow{SandboxID: box, Type: protocol.CloudEventWIPFailed, Data: map[string]any{"branch": "work-of-" + th.Code}}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(tok, path string) (int, string) {
		t.Helper()
		rec := f.do(tok, f.teamWS.ID, http.MethodGet, path, nil)
		return rec.Code, rec.Body.String()
	}
	list := func(tok, query string) protocol.CloudSandboxPage {
		t.Helper()
		code, raw := get(tok, "/api/cloud/sandboxes"+query)
		var out protocol.CloudSandboxPage
		if err := json.Unmarshal([]byte(raw), &out); err != nil || code != http.StatusOK {
			t.Fatalf("%s: %d %.200s", query, code, raw)
		}
		return out
	}
	agent, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, private.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []struct {
		name, token  string
		shared, priv bool // the list has the sandbox
		names        bool // of the private thread
	}{
		{"creator", f.creatorTok, true, true, true},
		{"admin", f.adminTok, true, true, false},
		{"viewer", f.viewerTok, false, false, false},
		{"agent of the private thread", agent, false, true, true},
	} {
		_, raw := get(who.token, "/api/cloud/sandboxes")
		if strings.Contains(raw, sharedBox) != who.shared || strings.Contains(raw, privateBox) != who.priv {
			t.Errorf("%s: the list has the shared one %v, the private one %v", who.name, strings.Contains(raw, sharedBox), strings.Contains(raw, privateBox))
		}
		if namesThread(raw, private) != who.names || namesThread(raw, shared) != who.shared {
			t.Errorf("%s: the list names the private thread %v, the shared one %v", who.name, namesThread(raw, private), namesThread(raw, shared))
		}
		if code, raw := get(who.token, "/api/cloud/sandboxes/"+privateBox); namesThread(raw, private) != who.names || (code == http.StatusOK) != who.priv {
			t.Errorf("%s: the details: %d, name the thread %v", who.name, code, namesThread(raw, private))
		}
		if code, raw := get(who.token, "/api/cloud/sandboxes/"+privateBox+"/events"); (code == http.StatusOK) != who.names || namesThread(raw, private) != who.names {
			t.Errorf("%s: the events: %d, name the thread %v", who.name, code, namesThread(raw, private))
		}
		for _, q := range []string{"?threadId=" + private.ID, "?q=" + private.Code, "?q=" + private.ID + "&limit=1"} {
			if got := list(who.token, q); (len(got.Sandboxes) > 0) != (who.names) && who.name != "agent of the private thread" || (len(got.Sandboxes) == 0 && got.Next != "") {
				t.Errorf("%s asks for %s: %d rows, next %q", who.name, q, len(got.Sandboxes), got.Next)
			}
		}
	}

	// What an admin keeps.
	for _, sb := range list(f.adminTok, "?q="+privateBox).Sandboxes {
		if sb.ThreadID != "" || sb.Thread != nil || sb.Error != "" || sb.StateReason != "" || sb.OwnerUserID != f.creator.ID || sb.OwnerName == "" ||
			sb.State != protocol.CloudSandboxRunning || sb.MemoryMB == 0 || sb.CostMicros != 456 || sb.Failure != 1 {
			t.Errorf("an admin reads %+v", sb)
		}
	}
	if n := len(list(f.adminTok, "?q="+privateBox).Sandboxes); n != 1 {
		t.Errorf("an admin finds %d sandboxes by the id", n)
	}

	// Live updates.
	srv := httptest.NewServer(f.router)
	t.Cleanup(srv.Close)
	heard := map[string]*listener{}
	for name, tok := range map[string]string{"creator": f.creatorTok, "editor": f.editorTok, "admin": f.adminTok, "viewer": f.viewerTok} {
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/events?token="+tok+"&workspaceId="+f.teamWS.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		l := &listener{conn: conn, frames: make(chan string, 64)}
		go func() {
			defer close(l.frames)
			for {
				_, raw, err := conn.ReadMessage()
				if err != nil {
					return
				}
				l.frames <- string(raw)
			}
		}()
		l.heard(t, "ready")
		heard[name] = l
	}
	row, err := f.store.GetCloudSandbox(f.ctx, privateBox)
	if err != nil {
		t.Fatal(err)
	}
	f.srv.BroadcastCloudSandbox(f.srv.cloud.View(row))
	for name, want := range map[string]struct{ hears, names bool }{"creator": {true, true}, "editor": {true, true}, "admin": {true, false}, "viewer": {false, false}} {
		raw := strings.Join(heard[name].heard(t, "after"), "\n")
		if strings.Contains(raw, privateBox) != want.hears || namesThread(raw, private) != want.names {
			t.Errorf("%s hears of the sandbox %v, of its thread %v", name, strings.Contains(raw, privateBox), namesThread(raw, private))
		}
	}

	// An admin can still act on it, and the answer doesn't name the thread either.
	if rec := f.do(f.adminTok, f.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+privateBox+"/timeout", map[string]any{"minutes": 30}); rec.Code != http.StatusOK || namesThread(rec.Body.String(), private) {
		t.Errorf("an admin extends it: %d, names the thread %v", rec.Code, namesThread(rec.Body.String(), private))
	}

	// The thread is deleted: its person still knows it, an admin doesn't learn its id.
	exec(`DELETE FROM threads WHERE id = $1`, private.ID)
	if _, raw := get(f.adminTok, "/api/cloud/sandboxes"); strings.Contains(raw, private.ID) || !strings.Contains(raw, privateBox) {
		t.Errorf("an admin, after the thread was deleted: %.300s", raw)
	}
	if _, raw := get(f.creatorTok, "/api/cloud/sandboxes"); !strings.Contains(raw, private.ID) {
		t.Errorf("its person, after the thread was deleted: %.300s", raw)
	}
}
