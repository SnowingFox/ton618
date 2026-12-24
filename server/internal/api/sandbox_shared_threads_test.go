package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (d *sharedDisk) get(token, path string, out any) string {
	d.t.Helper()
	rec := d.do(token, d.teamWS.ID, http.MethodGet, path, nil)
	if rec.Code != http.StatusOK {
		d.t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		d.t.Fatal(err)
	}
	return rec.Body.String()
}

func names(refs []protocol.CloudThreadRef) string {
	var out []string
	for _, r := range refs {
		out = append(out, r.Title)
	}
	return strings.Join(out, ",")
}

// Every answer that shows a sandbox says who else works there. A thread that the reader can't open is only counted.
func TestAnswersSayWhoElseWorksInASandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	answers := func(token string) map[string]protocol.CloudSharedThreads {
		t.Helper()
		out := map[string]protocol.CloudSharedThreads{}
		var detail protocol.CloudSandboxDetail
		d.get(token, "/api/cloud/sandboxes/"+d.st.Row.ID, &detail)
		out["details"] = detail.Sandbox.CloudSharedThreads
		var page protocol.CloudSandboxPage
		d.get(token, "/api/cloud/sandboxes?threadId="+d.owner.ID, &page)
		if len(page.Sandboxes) != 1 {
			t.Fatalf("list %+v", page)
		}
		out["list"] = page.Sandboxes[0].CloudSharedThreads
		var own protocol.CloudSandbox
		d.get(token, "/api/threads/"+d.joined.ID+"/sandbox", &own)
		out["the thread's own"] = own.CloudSharedThreads
		if token == d.creatorTok {
			var mem protocol.CloudMemory
			d.get(token, "/api/cloud/memory", &mem)
			if len(mem.Sandboxes) != 1 {
				t.Fatalf("memory %+v", mem)
			}
			out["memory"] = mem.Sandboxes[0].CloudSharedThreads
		}
		return out
	}
	want := func(when, token string, check func(protocol.CloudSharedThreads) bool) {
		t.Helper()
		for where, got := range answers(token) {
			if !check(got) {
				t.Errorf("%s, %s: %+v", when, where, got)
			}
		}
	}
	want("two threads", d.creatorTok, func(s protocol.CloudSharedThreads) bool {
		return names(s.SharedWith) == "joined" && s.SharedHidden == 0 && !s.SharedClosed && s.LeftUnsaved == nil && !s.NoThread && s.WasShared
	})
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}', title = 'secret' WHERE id = $1`, d.joined.ID)
	var detail protocol.CloudSandboxDetail
	raw := d.get(d.adminTok, "/api/cloud/sandboxes/"+d.st.Row.ID, &detail)
	if s := detail.Sandbox; s.SharedHidden != 1 || len(s.SharedWith) != 0 || !s.SharedClosed || strings.Contains(raw, "secret") || strings.Contains(raw, d.joined.ID) {
		t.Errorf("an admin who can't open it: %s", raw)
	}
	if left, err := d.store.LeaveCloudSandbox(ctx, d.st.Row.ID, d.joined.ID, "", false); err != nil || !left {
		t.Fatal(left, err)
	}
	d.get(d.creatorTok, "/api/cloud/sandboxes/"+d.st.Row.ID, &detail)
	if s := detail.Sandbox; names(s.LeftUnsaved) != "secret" || s.SharedWith != nil || !s.WasShared {
		t.Errorf("it left without a proven save: %+v", s.CloudSharedThreads)
	}
	d.sql(`UPDATE cloud_sandbox_members SET deleted_at = NOW() WHERE thread_id = $1`, d.joined.ID) // no deletion does that any more while work is unsaved
	d.sql(`DELETE FROM threads WHERE id = $1`, d.joined.ID)
	detail = protocol.CloudSandboxDetail{}
	d.get(d.creatorTok, "/api/cloud/sandboxes/"+d.st.Row.ID, &detail)
	if s := detail.Sandbox; s.LeftUnsavedHidden != 1 || s.LeftUnsaved != nil || !s.SharedClosed {
		t.Errorf("a deleted thread: %+v", s.CloudSharedThreads)
	}
	if _, err := d.store.RetireFromCloudSandbox(ctx, d.st.Row.ID, d.owner.ID, nil); err != nil {
		t.Fatal(err)
	}
	var mem protocol.CloudMemory
	d.get(d.creatorTok, "/api/cloud/memory", &mem)
	if u := mem.Sandboxes[0]; !u.NoThread || u.WorkspaceID != d.teamWS.ID || u.ThreadID != "" {
		t.Errorf("no thread uses it: %+v", u)
	}
}

func TestASandboxOfOneThreadSaysNothingAboutOthers(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	d.sql(`DELETE FROM cloud_sandbox_members WHERE sandbox_id = $1`, d.st.Row.ID)
	var detail protocol.CloudSandboxDetail
	raw := d.get(d.creatorTok, "/api/cloud/sandboxes/"+d.st.Row.ID, &detail)
	for _, field := range []string{"sharedWith", "sharedHidden", "sharedClosed", "leftUnsaved", "noThread", "wasShared"} {
		if strings.Contains(raw, field) {
			t.Errorf("%s in %s", field, raw)
		}
	}
}

// The events of a shared sandbox name the thread of each turn, when the reader can open it.
func TestEventsNameTheThreadOfATurn(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	for _, th := range []protocol.Thread{d.owner, d.joined} {
		tr, err := d.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "x", Status: protocol.TurnStatusRunning})
		if err != nil {
			t.Fatal(err)
		}
		release, err := d.svc.HoldChecked(ctx, d.st, tr.ID, tr.ID)
		if err != nil {
			t.Fatal(err)
		}
		release(ctx)
	}
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	turns := func(token string) (out []string) {
		t.Helper()
		var page struct{ Events []protocol.CloudSandboxEvent }
		d.get(token, "/api/cloud/sandboxes/"+d.st.Row.ID+"/events", &page)
		for _, e := range page.Events {
			if e.Type != protocol.CloudEventTurnStarted {
				if e.Thread != nil {
					t.Errorf("%s names a thread", e.Type)
				}
				continue
			}
			if e.Thread == nil {
				out = append(out, "?")
			} else {
				out = append(out, e.Thread.Title)
			}
		}
		return out
	}
	if got := strings.Join(turns(d.creatorTok), ","); got != "owner,joined" && got != "joined,owner" {
		t.Errorf("the creator reads %q", got)
	}
	// Events can name files of any thread on the disk, so who can't open all of them gets none.
	if rec := d.do(d.adminTok, d.teamWS.ID, http.MethodGet, "/api/cloud/sandboxes/"+d.st.Row.ID+"/events", nil); rec.Code != http.StatusNotFound {
		t.Errorf("an admin who can open only one of them: %d %s", rec.Code, rec.Body)
	}
	d.sql(`UPDATE threads SET visibility = 'workspace' WHERE id = $1`, d.joined.ID)
	if got := strings.Join(turns(d.adminTok), ","); got != "owner,joined" && got != "joined,owner" {
		t.Errorf("an admin who can open both reads %q", got)
	}
}

// listen is what a person's open page hears from now on.
func (d *sharedDisk) listen(url, token string) *listener {
	d.t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(url, "http")+"/ws/events?token="+token+"&workspaceId="+d.teamWS.ID, nil)
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { _ = conn.Close() })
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
	l.heard(d.t, "ready")
	return l
}

// The other threads of a shared sandbox hear that something changed, and nothing else: their page reads it again. Not for
// a heartbeat, and only people who can open that thread. The event with the sandbox never says who else works there.
func TestOtherThreadsHearThatTheirSandboxChanged(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	srv := httptest.NewServer(d.router)
	t.Cleanup(srv.Close)
	creator, viewer := d.listen(srv.URL, d.creatorTok), d.listen(srv.URL, d.viewerTok)
	tell := func(when string, want bool) {
		t.Helper()
		d.srv.BroadcastCloudSandbox(d.svc.View(d.row()))
		heard := func(l *listener) (about, all string) {
			for _, raw := range l.heard(t, when) {
				all += raw
				if strings.Contains(raw, d.joined.ID) {
					about += raw
				}
			}
			return about, all
		}
		about, all := heard(creator)
		if (about != "") != want {
			t.Errorf("%s: the creator hears about the joined thread %q, want %v", when, about, want)
		}
		if strings.Contains(about, d.st.Row.ID) || strings.Contains(all, "sharedWith") || strings.Contains(all, "wasShared") {
			t.Errorf("%s: the event says too much: %s", when, all)
		}
		if about, _ := heard(viewer); about != "" {
			t.Errorf("%s: somebody who can't open the thread hears about it: %s", when, about)
		}
	}
	tell("first", true)
	tell("again, a heartbeat", false)
	release, err := d.svc.HoldChecked(ctx, d.st, "turn", "")
	if err != nil {
		t.Fatal(err)
	}
	tell("a turn began", true)
	release(ctx)
	tell("it ended", true)
	if _, err := d.store.LeaveCloudSandbox(ctx, d.st.Row.ID, d.joined.ID, "", true); err != nil {
		t.Fatal(err)
	}
	tell("it left", true)
	tell("long after it left", false)
}

// The server's operator reads how many threads share a sandbox, and the names only of those that they can open.
func TestTheOperatorCountsThreadsTheyCannotOpen(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}', title = 'secret plan' WHERE id = $1`, d.joined.ID)
	for name, tc := range map[string]struct {
		person, token string
		named         bool
	}{
		"somebody outside of the workspace": {d.outsider.ID, d.outsideTok, false},
		"the person of the thread":          {d.creator.ID, d.creatorTok, true},
	} {
		d.srv.cfg.OfficialGateway.OwnerUserID = tc.person
		for _, path := range []string{"/api/admin/cloud/sandboxes?workspaceId=" + d.teamWS.ID, "/api/admin/cloud/sandboxes/" + d.st.Row.ID} {
			rec := d.do(tc.token, "", http.MethodGet, path, nil)
			body := rec.Body.String()
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: GET %s = %d %s", name, path, rec.Code, body)
			}
			if got := strings.Contains(body, "secret plan") || strings.Contains(body, d.joined.ID); got != tc.named {
				t.Errorf("%s: GET %s names the private thread %v, want %v", name, path, got, tc.named)
			}
			if !tc.named && !strings.Contains(body, `"sharedHidden":1`) {
				t.Errorf("%s: GET %s doesn't count it: %s", name, path, body)
			}
			if !strings.Contains(body, `"wasShared":true`) {
				t.Errorf("%s: GET %s doesn't say that it was shared", name, path)
			}
		}
	}
}
