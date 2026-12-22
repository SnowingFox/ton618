package main

import (
	"bytes"
	"errors"
	"io"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDropsAreKeptForADayAndShownInStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.state.json")
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	w := newStateWriter(path, daemonState{Drops: []connectionDrop{{At: now.Add(-25 * time.Hour), Reason: "old"}}})
	w.now = func() time.Time { return now }
	w.connected()
	w.disconnected(&websocket.CloseError{Code: websocket.CloseAbnormalClosure, Text: "unexpected EOF"})
	w.disconnected(errors.New("dial failed")) // still the same drop
	w.connected()
	now = now.Add(time.Hour)
	w.disconnected(&websocket.CloseError{Code: websocket.CloseGoingAway, Text: "the server is restarting"})

	st, err := readState(path)
	if err != nil || len(st.Drops) != 2 {
		t.Fatalf("drops on disk = %+v, %v", st.Drops, err)
	}
	sum := w.drops()
	if sum == nil || sum.Last24h != 2 || sum.LastReason != "the server is restarting" || sum.LastAt != "2026-12-22T13:00:00Z" {
		t.Fatalf("summary = %+v", sum)
	}
	if got := st.Drops[0].Reason; !strings.Contains(got, "cut without a reason") {
		t.Fatalf("reason of a 1006 = %q", got)
	}

	var out bytes.Buffer
	st.Drops[1].At = time.Now()
	printStatus(&out, statusReport{Paired: true, Service: "launchd", Daemon: &st})
	if !strings.Contains(out.String(), "connection lost 1 time(s) in 24 h") && !strings.Contains(out.String(), "connection lost 2 time(s) in 24 h") {
		t.Fatalf("status output:\n%s", out.String())
	}
}

func TestDeviceStreamGrace(t *testing.T) {
	logger := log.New(io.Discard, "", 0)
	for in, want := range map[string]time.Duration{"": 3 * time.Hour, "90m": 90 * time.Minute, "0": 0, "soon": 3 * time.Hour, "-5m": 3 * time.Hour} {
		t.Setenv(streamGraceEnv, in)
		if got := deviceStreamGrace(logger); got != want {
			t.Errorf("%s=%q gives %s, want %s", streamGraceEnv, in, got, want)
		}
	}
}
