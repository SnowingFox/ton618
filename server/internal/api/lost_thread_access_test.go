package api

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/gorilla/websocket"
)

// TON-360: whoever loses sight of a thread hears it (an id-only thread.updated, on which their page
// drops the thread), and only they do: the page of somebody who keeps access must not blink.

// lostNotices reads until `barrier` and returns the ids named by an id-only thread.updated.
func (f *wsFixture) lostNotices(conn *websocket.Conn, barrier string) map[string]bool {
	f.t.Helper()
	f.renameTarget(barrier)
	lost := map[string]bool{}
	for range 40 {
		frame := readFrame(f.t, conn)
		if tgt, ok := frame["target"].(map[string]any); ok && tgt["name"] == barrier {
			return lost
		}
		if id, _ := frame["threadId"].(string); frame["type"] == "thread.updated" && frame["thread"] == nil {
			lost[id] = true
		}
	}
	f.t.Fatalf("%s: no barrier", barrier)
	return nil
}

func (f *wsFixture) sideThreadOf(parent protocol.Thread) protocol.Thread {
	f.t.Helper()
	side, err := f.store.CreateThread(context.Background(), protocol.Thread{
		WorkspaceID: f.team.ID, TargetID: f.target.ID, Title: "Side", ParentThreadID: parent.ID,
		Visibility: parent.Visibility, CreatedByUserID: f.owner.ID, EditorUserIDs: parent.EditorUserIDs,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return side
}

func TestLostThreadAccessNamesTheSideThreadsToo(t *testing.T) {
	f := newWSFixture(t)
	side := f.sideThreadOf(f.thread)
	path := "/api/threads/" + f.thread.ID
	olive, max, erin := f.events(f.ownerSess), f.events(f.memberSess), f.events(f.erinSess)

	// Private, with Max as an editor: Erin loses both. Olive and Max keep them and hear nothing.
	body := map[string]any{"visibility": "private", "editorUserIds": []string{f.member.ID}}
	f.mustStatus(f.do(f.ownerSess, "PATCH", path, body), 200, "make private")
	for _, c := range []struct {
		name string
		conn *websocket.Conn
		want int
	}{{"olive", olive, 0}, {"max", max, 0}, {"erin", erin, 2}} {
		got := f.lostNotices(c.conn, "private-"+c.name)
		if len(got) != c.want || (c.want > 0 && (!got[f.thread.ID] || !got[side.ID])) {
			t.Errorf("private: %s was told about %v, want %d", c.name, got, c.want)
		}
	}

	// Max is taken off again: he loses both, and nobody else hears of it. His socket on the side
	// thread ends with it, not at the next periodic check.
	sock := f.dial("/ws/threads/"+side.ID+"?after_seq=0", f.memberSess)
	readFrame(t, sock)
	f.mustStatus(f.do(f.ownerSess, "PATCH", path, map[string]any{"editorUserIds": []string{}}), 200, "remove max")
	if got := f.lostNotices(max, "removed-max"); len(got) != 2 || !got[f.thread.ID] || !got[side.ID] {
		t.Errorf("removed: max was told about %v, want the thread and its side thread", got)
	}
	if got := f.lostNotices(olive, "removed-olive"); len(got) != 0 {
		t.Errorf("removed: olive was told about %v", got)
	}
	_ = sock.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		var frame map[string]any
		if err := sock.ReadJSON(&frame); err != nil {
			t.Fatalf("the side thread's socket was not cut off: %v", err)
		}
		if frame["type"] == "error" && frame["code"] == "forbidden" {
			break
		}
	}
}

func TestRecruitingAThreadTellsTheEditorsItLoses(t *testing.T) {
	f := newWSFixture(t)
	ctx := context.Background()
	room, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.team.ID, TargetID: f.target.ID, Title: "Room", IsCaptain: true, CaptainKind: "workstream",
		Visibility: "workspace", CreatedByUserID: f.owner.ID, EditorUserIDs: []string{f.member.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	private, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.team.ID, TargetID: f.target.ID, Title: "Private", Visibility: "private",
		CreatedByUserID: f.owner.ID, EditorUserIDs: []string{f.erin.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	erin, max := f.events(f.erinSess), f.events(f.memberSess)
	f.mustStatus(f.do(f.ownerSess, "POST", "/api/captains/"+room.ID+"/crew", map[string]any{"threadId": private.ID}), 200, "recruit")
	if got := f.lostNotices(erin, "recruit-erin"); !got[private.ID] {
		t.Errorf("erin is no member of the workstream and was not told: %v", got)
	}
	if got := f.lostNotices(max, "recruit-max"); len(got) != 0 {
		t.Errorf("max gained access and was told he lost it: %v", got)
	}
}
