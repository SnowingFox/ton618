package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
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
	var f *joinFixture // one for each case: a connection that ends late would write its earlier input again
	input := func() time.Time {
		at, _, err := f.store.SeeCloudScreens(f.ctx, f.box.ID, time.Time{}, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return at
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
			f = newJoinFixture(t)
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

// A page that asks by itself, for a terminal or a desktop, wakes nothing, also when only the provider knows that the sandbox
// sleeps. After a click it wakes.
func TestOnlyAClickWakesASandboxThatOurRowSaysRuns(t *testing.T) {
	for _, what := range []string{"the desktop's start", "what the desktop shows", "a terminal"} {
		for _, asked := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, asked %v", what, asked), func(t *testing.T) {
				sim := e2btest.New(e2btest.Options{APIKey: "test-e2b-key", Desktop: true, Templates: map[string]e2btest.TemplateMeta{
					"ton618-agent": {Capabilities: &e2btest.TemplateCapabilities{PTY: true, Desktop: true, Ports: true, DesktopPort: 6080}}}})
				t.Cleanup(sim.Close)
				f, ts, box := setupShellTestEnv(t, sim.URL)
				if _, err := f.store.Pool().Exec(f.ctx, `UPDATE cloud_sandboxes SET expires_at = now() - interval '1 minute' WHERE id = $1`, box.ID); err != nil {
					t.Fatal(err)
				}
				f.srv.cloud.InvalidateConn(box.ID) // a server that has just started
				sim.Expire(box.ProviderRef)
				eventually(t, "the provider pauses it", func() bool { return sim.Sandbox(box.ProviderRef).State == "paused" })
				query := ""
				if asked {
					query = "?asked=1"
				}
				switch what {
				case "the desktop's start":
					rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+box.ID+"/desktop/start", map[string]any{"asked": asked})
					if (rec.Code == http.StatusOK) != asked || !asked && !strings.Contains(rec.Body.String(), "sandbox_not_running") {
						t.Errorf("%d %s", rec.Code, rec.Body)
					}
				case "what the desktop shows":
					c, resp, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+box.ID+"/desktop"+query, f.creatorTok, f.teamWS.ID)
					if err == nil {
						_ = c.Close()
					} else if !asked && (resp == nil || resp.StatusCode != http.StatusConflict) {
						t.Errorf("%v %v", resp, err)
					}
				case "a terminal":
					c, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+box.ID+"/shell"+query, f.creatorTok, f.teamWS.ID)
					if err != nil {
						t.Fatal(err)
					}
					defer c.Close()
					if _, ctrls := readShellUntil(t, c, "", 5*time.Second); !asked && ctrls[len(ctrls)-1].Code != "sandbox_sleeping" {
						t.Errorf("%+v", ctrls)
					}
					if asked {
						return // it has the shell's own address, which wakes nothing: the reconciler sees the pause
					}
				}
				if state := sim.Sandbox(box.ProviderRef).State; (state == "running") != asked {
					t.Errorf("the provider says %s", state)
				}
			})
		}
	}
}
