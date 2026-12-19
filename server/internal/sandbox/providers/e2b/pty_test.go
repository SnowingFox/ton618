package e2b_test

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

func readUntil(t *testing.T, ch <-chan sandbox.PTYEvent, substr string, timeout time.Duration) (string, *sandbox.PTYEvent) {
	t.Helper()
	var buf strings.Builder
	deadline := time.After(timeout)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("PTY stream closed before %q (got %q)", substr, buf.String())
			}
			if len(ev.Data) > 0 {
				buf.Write(ev.Data)
				if substr != "" && strings.Contains(buf.String(), substr) {
					return buf.String(), &ev
				}
			}
			if ev.Exited {
				if substr == "" {
					return buf.String(), &ev
				}
				t.Fatalf("PTY exited (code=%d) before %q (got %q)", ev.ExitCode, substr, buf.String())
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %q (got %q)", substr, buf.String())
		}
	}
}

func TestE2BPTYStartInputResizeConnectExit(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k"})
	defer srv.Close()
	d := newDriver(t, srv, "auto")
	if !d.Capabilities().PTY {
		t.Fatal("e2b driver must advertise Capabilities.PTY = true")
	}

	ctx := context.Background()
	meta := sandbox.CallMeta{RequestID: "req_pty1"}
	conn, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{
		Key:       "sbx_pty1",
		Size:      sandbox.Size{VCPU: 2, MemoryMB: 2048},
		Timeout:   time.Minute,
		OnTimeout: sandbox.OnTimeoutKill,
		Metadata:  map[string]string{"ton618.scope": "pty-test"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	sess, err := d.StartPTY(ctx, meta, conn, sandbox.PTYSpec{
		Cwd:  "/workspace",
		Cols: 100,
		Rows: 30,
		Tag:  "shell-1",
	})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	if sess.PID() == 0 {
		t.Fatal("expected non-zero PTY pid")
	}
	pid := sess.PID()

	// Initial prompt arrives at /workspace.
	readUntil(t, sess.Events(), "/workspace", 3*time.Second)

	// Send pwd and verify output.
	if err := sess.Write(ctx, []byte("pwd\n")); err != nil {
		t.Fatalf("Write pwd: %v", err)
	}
	readUntil(t, sess.Events(), "/workspace\r\n", 3*time.Second)

	// Resize and check via stty size + recorded server resize.
	if err := sess.Resize(ctx, 132, 42); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if resizes := srv.PTYResizes(conn.Ref, pid); len(resizes) != 1 || resizes[0] != [2]uint32{132, 42} {
		t.Fatalf("unexpected resizes: %v", resizes)
	}
	if err := sess.Write(ctx, []byte("stty size\n")); err != nil {
		t.Fatalf("Write stty: %v", err)
	}
	readUntil(t, sess.Events(), "42 132", 3*time.Second)

	// Detach stream (Close) without killing the process, then ConnectPTY to reattach!
	if err := sess.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !srv.PTYAlive(conn.Ref, pid) {
		t.Fatal("Close should detach without killing the PTY process")
	}

	reattached, err := d.ConnectPTY(ctx, meta, conn, pid, "")
	if err != nil {
		t.Fatalf("ConnectPTY: %v", err)
	}
	if reattached.PID() != pid {
		t.Fatalf("reattached pid = %d, want %d", reattached.PID(), pid)
	}
	if err := reattached.Write(ctx, []byte("echo reconnected-ok\n")); err != nil {
		t.Fatalf("Write after reattach: %v", err)
	}
	readUntil(t, reattached.Events(), "reconnected-ok", 3*time.Second)

	// Clean exit with non-zero code.
	if err := reattached.Write(ctx, []byte("exit 7\n")); err != nil {
		t.Fatalf("Write exit: %v", err)
	}
	_, endEv := readUntil(t, reattached.Events(), "", 3*time.Second)
	if endEv == nil || !endEv.Exited || endEv.ExitCode != 7 {
		t.Fatalf("expected exit code 7, got %+v", endEv)
	}
	if srv.PTYAlive(conn.Ref, pid) {
		t.Fatal("process should no longer be alive after exit")
	}

	// Connecting to an exited process returns ErrNotFound.
	if _, err := d.ConnectPTY(ctx, meta, conn, pid, ""); !errors.Is(err, sandbox.ErrNotFound) {
		t.Fatalf("ConnectPTY on exited pid: want ErrNotFound, got %v", err)
	}
}

func TestE2BPTYSignalTerminates(t *testing.T) {
	srv := e2btest.New(e2btest.Options{APIKey: "k"})
	defer srv.Close()
	d := newDriver(t, srv, "auto")

	ctx := context.Background()
	meta := sandbox.CallMeta{RequestID: "req_pty2"}
	conn, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{
		Key:       "sbx_pty2",
		Size:      sandbox.Size{VCPU: 2, MemoryMB: 2048},
		Timeout:   time.Minute,
		OnTimeout: sandbox.OnTimeoutKill,
		Metadata:  map[string]string{"ton618.scope": "pty-test"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sess, err := d.StartPTY(ctx, meta, conn, sandbox.PTYSpec{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("StartPTY: %v", err)
	}
	readUntil(t, sess.Events(), "/workspace", 3*time.Second)
	if err := sess.Signal(ctx, "SIGTERM"); err != nil {
		t.Fatalf("Signal SIGTERM: %v", err)
	}
	_, endEv := readUntil(t, sess.Events(), "", 3*time.Second)
	if endEv == nil || !endEv.Exited {
		t.Fatalf("expected Exited event after SIGTERM, got %+v", endEv)
	}
}

func TestE2BPTYEarlyCleanEndStreamDoesNotPanic(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/connect+json")
		w.WriteHeader(http.StatusOK)
		// Send immediate clean EndStream (flag 0x02, "{}") before any StartEvent.
		payload := []byte("{}")
		hdr := [5]byte{0x02}
		binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
		_, _ = w.Write(hdr[:])
		_, _ = w.Write(payload)
	}))
	defer ts.Close()

	d, err := e2b.New(e2b.Config{APIKey: "k", APIURL: ts.URL, SandboxURL: ts.URL})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := d.StartPTY(context.Background(), sandbox.CallMeta{RequestID: "req_early"}, sandbox.Conn{Ref: "sbx", AccessToken: "tok"}, sandbox.PTYSpec{})
	if err != nil {
		t.Fatalf("StartPTY early clean EndStream: %v", err)
	}
	defer sess.Close()
	select {
	case _, ok := <-sess.Events():
		if ok {
			t.Fatal("expected Events channel to close cleanly")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Events channel to close")
	}
}
