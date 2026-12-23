package handoff

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

const lateChildEnv = "TON618_TEST_LATE_CHILD"

func serveText(ln net.Listener, text string) *http.Server {
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, text) })}
	go func() { _ = srv.Serve(ln) }()
	return srv
}

// TestLateChild is the new server of the test below: it takes the socket only after a while.
func TestLateChild(t *testing.T) {
	if os.Getenv(lateChildEnv) != "1" {
		t.Skip("runs as a child process")
	}
	time.Sleep(time.Second)
	ln, inherited, err := AcquireListener("")
	if err != nil || !inherited {
		t.Fatal(inherited, err)
	}
	serveText(ln, "new")
	SignalReady()
	time.Sleep(4 * time.Second)
}

// Somebody visits while the new process starts. The old server can stop listening at once all the same, and
// the next visitor reaches the new one.
func TestHandoffDoesNotBlockTheOldServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	old := serveText(ln, "old")
	get := func() string {
		client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
		res, err := client.Get("http://" + ln.Addr().String())
		if err != nil {
			return err.Error()
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return string(body)
	}
	visited := make(chan string, 1)
	time.AfterFunc(400*time.Millisecond, func() { visited <- get() })
	child, err := SpawnChild(os.Args[0], []string{"-test.run=^TestLateChild$"}, ln, nil, "", map[string]string{lateChildEnv: "1"}, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := <-visited; got != "old" {
		t.Fatalf("while the new process starts: %q", got)
	}
	ended := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		ended <- old.Shutdown(ctx)
	}()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(2 * time.Second):
		t.Error("the old server can't stop listening")
	}
	if got := get(); got != "new" {
		t.Errorf("the first visitor afterwards gets %q", got)
	}
	<-child.Exited
}
