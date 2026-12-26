package api

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

type joinFixture struct {
	*sharingFixture
	url string
	box protocol.CloudSandbox
}

func newJoinFixture(t *testing.T) *joinFixture {
	t.Helper()
	e2bSrv := e2btest.New(e2btest.Options{APIKey: "test-e2b-key"})
	t.Cleanup(e2bSrv.Close)
	f, ts, box := setupShellTestEnv(t, e2bSrv.URL)
	return &joinFixture{sharingFixture: f, url: ts.URL, box: box}
}

// shell opens a shell, or joins the one with pid, and returns what the server says at last: ready or an error.
func (f *joinFixture) shell(token string, pid uint32) (*websocket.Conn, shellControlMsg) {
	f.t.Helper()
	path := "/ws/cloud/sandboxes/" + f.box.ID + "/shell"
	if pid != 0 {
		path += fmt.Sprintf("?pid=%d", pid)
	}
	c, _, err := dialShellWS(f.t, f.url, path, token, f.teamWS.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = c.Close() })
	_, ctrls := readShellUntil(f.t, c, "", 10*time.Second)
	return c, ctrls[len(ctrls)-1]
}

func (f *joinFixture) join(token string, pid uint32) *websocket.Conn {
	f.t.Helper()
	c, ready := f.shell(token, pid)
	if ready.Type != "ready" || !ready.Reattached || ready.PID != pid {
		f.t.Fatalf("join %d: %+v", pid, ready)
	}
	return c
}

// events are the shell's events in their order: "opened ada", "joined bob ada".
func (f *joinFixture) events() (out []string) {
	f.t.Helper()
	evs, err := f.store.ListCloudSandboxEvents(f.ctx, f.box.ID, 0, 200)
	if err != nil {
		f.t.Fatal(err)
	}
	who := map[string]string{f.creator.ID: "creator", f.editor.ID: "editor", "": "nobody"}
	for _, e := range evs {
		switch e.Type {
		case protocol.CloudEventShellOpened:
			out = append(out, "opened "+who[e.ActorID])
		case protocol.CloudEventShellJoined:
			by, _ := e.Data["opened_by"].(string)
			if name, _ := e.Data["opened_by_name"].(string); by == f.creator.ID && name != f.creator.Name {
				f.t.Errorf("the opener's name is %q, want %q", name, f.creator.Name)
			}
			out = append(out, "joined "+who[e.ActorID]+" "+who[by])
		case protocol.CloudEventShellClosed:
			out = append(out, "closed "+who[e.ActorID])
		}
	}
	return out
}

func (f *joinFixture) want(when string, want ...string) {
	f.t.Helper()
	if got := f.events(); !slices.Equal(got, want) {
		f.t.Errorf("%s: %q, want %q", when, got, want)
	}
}

// forget is what a restart, or a second server, knows of open shells: nothing.
func (f *joinFixture) forget() {
	f.srv.shellSessions.mu.Lock()
	defer f.srv.shellSessions.mu.Unlock()
	f.srv.shellSessions.byBox = nil
}

func TestJoiningSomebodyElsesShellLeavesAnEvent(t *testing.T) {
	grace := shellDetachGraceNS.Swap(int64(time.Minute))
	t.Cleanup(func() { shellDetachGraceNS.Store(grace) })
	f := newJoinFixture(t)
	_, opened := f.shell(f.creatorTok, 0)
	pid := opened.PID
	f.want("the creator opens one", "opened creator")

	first := f.join(f.editorTok, pid)
	f.want("the editor joins", "opened creator", "joined editor creator") // it is there before "ready"
	second := f.join(f.editorTok, pid)
	_ = first.Close()
	_ = second.Close()
	f.join(f.editorTok, pid)
	f.want("another connection of theirs, and one that comes back", "opened creator", "joined editor creator")
	f.join(f.creatorTok, pid)
	f.want("the creator in their own", "opened creator", "joined editor creator")

	_, own := f.shell(f.editorTok, 0)
	f.join(f.creatorTok, own.PID)
	f.want("the other way round", "opened creator", "joined editor creator", "opened editor", "joined creator editor")
}

func TestJoiningAgainAfterLeavingLeavesAnotherEvent(t *testing.T) {
	grace := shellDetachGraceNS.Swap(int64(50 * time.Millisecond))
	t.Cleanup(func() { shellDetachGraceNS.Store(grace) })
	f := newJoinFixture(t)
	_, opened := f.shell(f.creatorTok, 0)
	_ = f.join(f.editorTok, opened.PID).Close()
	eventually(t, "the editor has left", func() bool {
		f.srv.shellSessions.mu.Lock()
		defer f.srv.shellSessions.mu.Unlock()
		rec, _ := f.srv.shellSessions.findLocked(f.box.ID, opened.PID)
		return rec != nil && len(rec.visits) == 0
	})
	f.join(f.editorTok, opened.PID)
	f.want("joined twice", "opened creator", "joined editor creator", "joined editor creator")
}

// A server that has just started reads from the events whose shell it is.
func TestJoiningAShellThatThisServerDoesNotKnow(t *testing.T) {
	f := newJoinFixture(t)
	_, opened := f.shell(f.creatorTok, 0)
	f.forget()
	f.join(f.editorTok, opened.PID)
	f.want("after a restart", "opened creator", "joined editor creator")
	f.join(f.creatorTok, opened.PID)
	f.want("the creator comes back", "opened creator", "joined editor creator")

	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE cloud_sandbox_events SET data = '{}' WHERE sandbox_id = $1`, f.box.ID); err != nil {
		t.Fatal(err)
	}
	f.forget()
	f.join(f.editorTok, opened.PID)
	if got := f.events(); got[len(got)-1] != "joined editor nobody" {
		t.Errorf("nobody knows whose it is: %q", got)
	}
}

// refuseJoins lets the database refuse the event of a join, until the returned function is called.
func (f *joinFixture) refuseJoins() (stop func()) {
	f.t.Helper()
	exec := func(sql string) {
		f.t.Helper()
		if _, err := f.store.Pool().Exec(f.ctx, sql); err != nil {
			f.t.Fatal(err)
		}
	}
	fn := "refuse_" + randomHex(4)
	exec(`CREATE FUNCTION ` + fn + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$`)
	exec(`CREATE TRIGGER ` + fn + ` BEFORE INSERT ON cloud_sandbox_events FOR EACH ROW WHEN (NEW.sandbox_id = '` + f.box.ID + `' AND NEW.type = 'shell_joined') EXECUTE FUNCTION ` + fn + `()`)
	stop = func() { exec(`DROP FUNCTION IF EXISTS ` + fn + ` CASCADE`) }
	f.t.Cleanup(stop)
	return stop
}

func (f *joinFixture) answers(c *websocket.Conn, when string) {
	f.t.Helper()
	if err := c.WriteMessage(websocket.BinaryMessage, []byte("echo "+when+"\n")); err != nil {
		f.t.Fatalf("%s: %v", when, err)
	}
	readShellUntil(f.t, c, when, 5*time.Second)
}

// Nobody joins without the event, and the shell goes on for the person in it, also on a server that doesn't know it.
func TestNoJoiningWithoutItsEvent(t *testing.T) {
	for name, forget := range map[string]bool{"the same server": false, "another server": true} {
		t.Run(name, func(t *testing.T) {
			grace := shellDetachGraceNS.Swap(int64(50 * time.Millisecond))
			t.Cleanup(func() { shellDetachGraceNS.Store(grace) })
			f := newJoinFixture(t)
			mine, opened := f.shell(f.creatorTok, 0)
			if forget {
				f.forget()
			}
			stop := f.refuseJoins()
			if _, m := f.shell(f.editorTok, opened.PID); m.Type != "error" || m.Code != "connect_failed" {
				t.Fatalf("joined without an event: %+v", m)
			}
			time.Sleep(300 * time.Millisecond) // longer than an abandoned shell lives
			f.answers(mine, "still-mine")
			if _, _, known := f.srv.shellSessions.lookup(f.box.ID, opened.PID, ""); known == forget {
				t.Errorf("the server knows the shell: %v", known)
			}
			stop()
			f.join(f.editorTok, opened.PID)
			f.want("the next try", "opened creator", "joined editor creator")
		})
	}
}

// Its person has left. A refused join doesn't keep the shell longer.
func TestARefusedJoinLeavesTheEndOfAShellAlone(t *testing.T) {
	grace := shellDetachGraceNS.Swap(int64(time.Minute))
	t.Cleanup(func() { shellDetachGraceNS.Store(grace) })
	f := newJoinFixture(t)
	mine, opened := f.shell(f.creatorTok, 0)
	_ = mine.Close()
	timer := func() (end *time.Timer, reconnects int) {
		f.srv.shellSessions.mu.Lock()
		defer f.srv.shellSessions.mu.Unlock()
		rec, _ := f.srv.shellSessions.findLocked(f.box.ID, opened.PID)
		return rec.closeTimer, rec.reconnects
	}
	eventually(t, "the shell waits for its person", func() bool { end, _ := timer(); return end != nil })
	before, _ := timer()
	f.refuseJoins()
	if _, m := f.shell(f.editorTok, opened.PID); m.Type != "error" {
		t.Fatalf("%+v", m)
	}
	if after, reconnects := timer(); after != before || reconnects != 0 {
		t.Errorf("the refused join changed the end of the shell, %d reconnects", reconnects)
	}
}

// A pid can come again, for example after the sandbox was restarted.
func TestANewShellWithAnEarlierPidHasItsOwnOpener(t *testing.T) {
	var tr shellSessionTracker
	tr.arrive("sbx", 7, tr.open("sbx", 7, "/", "ada", "r1", nil), "bob")
	if by, visiting, _ := tr.lookup("sbx", 7, "bob"); by != "ada" || !visiting {
		t.Errorf("opened by %q, bob is in it: %v", by, visiting)
	}
	tr.open("sbx", 7, "/", "carol", "r2", nil)
	if by, visiting, _ := tr.lookup("sbx", 7, "bob"); by != "carol" || visiting {
		t.Errorf("the new shell: opened by %q, bob is in it: %v", by, visiting)
	}
}

// The terminal of a sandbox's agent is shared in the same way.
func TestJoiningAnAgentsTerminalLeavesAnEvent(t *testing.T) {
	tf := newTerminalFixture(t)
	if code, why := tf.wake("manual"); code != 200 {
		t.Fatalf("%d %s", code, why)
	}
	f := &joinFixture{sharingFixture: tf.sharingFixture, url: tf.url, box: tf.box}
	_, opened := f.shell(f.creatorTok, 0)
	f.join(f.editorTok, opened.PID)
	f.want("the editor joins", "opened creator", "joined editor creator")
}

// On a computer the pid of somebody else's shell leads to a shell of one's own.
func TestAShellOnAComputerCannotBeJoined(t *testing.T) {
	f := newDeviceShellFixture(t)
	th := f.createThread(f.tgtShared, "workspace", []string{f.bob.ID})
	open := func(token, query string) shellControlMsg {
		t.Helper()
		c, _, err := dialShellWS(t, f.ts.URL, "/ws/threads/"+th.ID+"/shell"+query, token, f.wsA.ID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.WriteJSON(shellClientMsg{Type: "terminate"}); _ = c.Close() })
		_, ctrls := readShellUntil(t, c, "", 10*time.Second)
		return ctrls[len(ctrls)-1]
	}
	alice := open(f.aliceTok, "")
	bob := open(f.bobTok, fmt.Sprintf("?pid=%d", alice.PID))
	if bob.Type != "ready" || bob.Reattached || bob.PID == alice.PID {
		t.Errorf("bob is in alice's shell %d: %+v", alice.PID, bob)
	}
}
