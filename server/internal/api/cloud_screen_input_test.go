package api

import (
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWhatATerminalAnswersByItselfIsNotTyped(t *testing.T) {
	for in, typed := range map[string]bool{
		"ls\r": true, "\r": true, "\x03": true, "\x1b": true, "\x1b[A": true, "\x1bOP": true, "\x1b[200~paste\x1b[201~": true,
		"\x1b[<0;10;5M": true, "你": true, "\x1b[Ix": true, "": false,
		"\x1b[I": false, "\x1b[O": false, "\x1b[12;40R": false, "\x1b[?1;2c": false, "\x1b[>0;276;0c": false, "\x1b[0n": false,
		"\x1b[?2026;2$y": false, "\x1b]11;rgb:1111/1212/1212\x1b\\": false, "\x1b]10;rgb:e8e8/e8e8/ecec\x07": false,
		"\x1bP1+r524742=38\x1b\\": false, "\x1b[I\x1b[12;40R": false,
	} {
		if isTyped([]byte(in)) != typed {
			t.Errorf("%q: typed is %v", in, !typed)
		}
	}
}

// Only what a person does is input, and any of them counts: a key, a key that types nothing, but no answer of the terminal.
func TestWhatIsInputInAShell(t *testing.T) {
	f := newJoinFixture(t)
	input := func() time.Time {
		at, _, err := f.store.SeeCloudScreens(f.ctx, f.box.ID, time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	forget := func() {
		if _, err := f.store.Pool().Exec(f.ctx, `DELETE FROM cloud_screens WHERE sandbox_id = $1`, f.box.ID); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		send  func(c *websocket.Conn) error
		input bool
	}{
		"nothing":                  {func(*websocket.Conn) error { return nil }, false},
		"an answer":                {func(c *websocket.Conn) error { return c.WriteMessage(websocket.BinaryMessage, []byte("\x1b[I")) }, false},
		"a new size":               {func(c *websocket.Conn) error { return c.WriteJSON(shellClientMsg{Type: "resize", Cols: 90, Rows: 30}) }, false},
		"a ping":                   {func(c *websocket.Conn) error { return c.WriteJSON(shellClientMsg{Type: "ping"}) }, false},
		"a key":                    {func(c *websocket.Conn) error { return c.WriteMessage(websocket.BinaryMessage, []byte("l")) }, true},
		"a key as text":            {func(c *websocket.Conn) error { return c.WriteJSON(shellClientMsg{Type: "input", Data: "l"}) }, true},
		"a key that types nothing": {func(c *websocket.Conn) error { return c.WriteJSON(shellClientMsg{Type: "here"}) }, true},
	} {
		t.Run(name, func(t *testing.T) {
			forget()
			c, ready := f.shell(f.creatorTok, 0)
			if ready.Type != "ready" {
				t.Fatalf("%+v", ready)
			}
			if err := tc.send(c); err != nil {
				t.Fatal(err)
			}
			if tc.input {
				eventually(t, "it is input", func() bool { return time.Since(input()) < time.Minute })
				return
			}
			time.Sleep(300 * time.Millisecond)
			if at := input(); at.Year() > 1970 {
				t.Errorf("it counts as input at %s", at)
			}
		})
	}
}
