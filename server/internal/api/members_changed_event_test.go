package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// An invitation, an invite link and a join each tell the workspace's open pages, and only them, that
// its members may have changed. The event names nobody.
func TestMembersChangedReachesTheWorkspaceOnly(t *testing.T) {
	f := newInviteLinkFixture(t)
	ts := httptest.NewServer(f.router)
	t.Cleanup(ts.Close)
	listen := func(who, ws string) *websocket.Conn {
		t.Helper()
		u := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/events?workspaceId=" + ws + "&token=" + f.sess[who]
		conn, _, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial(u, nil)
		if err != nil {
			t.Fatalf("listen as %s: %v", who, err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	// next returns the frames that arrive before the answer to a ping.
	next := func(conn *websocket.Conn) []map[string]any {
		t.Helper()
		if err := conn.WriteJSON(map[string]any{"type": "ping", "ts": "p"}); err != nil {
			t.Fatal(err)
		}
		var got []map[string]any
		for {
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var msg map[string]any
			if err := conn.ReadJSON(&msg); err != nil {
				t.Fatalf("read: %v", err)
			}
			if msg["type"] == "pong" {
				return got
			}
			got = append(got, msg)
		}
	}
	max, ola := listen("max", f.team.ID), listen("ola", f.personal["ola"].ID)
	next(max)
	next(ola)
	told := func(what string) {
		t.Helper()
		got := next(max)
		if len(got) != 1 || got[0]["type"] != "workspace.members_changed" {
			t.Fatalf("%s: a member got %v", what, got)
		}
		for key := range got[0] {
			if key != "type" && key != "ts" {
				t.Errorf("%s: the event carries %q", what, key)
			}
		}
		if other := next(ola); len(other) != 0 {
			t.Fatalf("%s: another workspace got %v", what, other)
		}
	}

	if rec := f.do("olive", http.MethodPost, "/api/workspaces/"+f.team.ID+"/invitations", map[string]any{"email": f.users["ola"].Email, "role": "member"}); rec.Code != http.StatusCreated {
		t.Fatalf("invitation: %d %s", rec.Code, rec.Body)
	}
	told("an email invitation")
	code, link, body := f.create("olive", map[string]any{"role": "member"})
	if code != http.StatusCreated {
		t.Fatalf("invite link: %d %s", code, body)
	}
	told("an invite link")
	if rec := f.do("nia", http.MethodPost, "/api/invite-links/accept", map[string]any{"token": tokenOf(t, link)}); rec.Code != http.StatusOK {
		t.Fatalf("join: %d %s", rec.Code, rec.Body)
	}
	told("a join")
}
