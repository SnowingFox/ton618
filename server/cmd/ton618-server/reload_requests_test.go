package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// visitors send requests to addr until stop, and stop returns how many there were and what failed. Half of
// them open a connection for each request, as most visitors do. The others keep theirs, as a proxy does.
func visitors(addr string) (stop func() (int64, []string)) {
	var (
		sent   atomic.Int64
		mu     sync.Mutex
		failed []string
		wg     sync.WaitGroup
		end    = make(chan struct{})
		began  = time.Now()
	)
	for i := range 8 {
		client := &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DisableKeepAlives: i%2 == 0}}
		wg.Go(func() {
			defer client.CloseIdleConnections()
			for n := 0; ; n++ {
				select {
				case <-end:
					return
				case <-time.After(time.Duration(3+i) * time.Millisecond):
				}
				// Go repeats a GET by itself when a kept connection was closed, but never a POST.
				method, path := "GET", "/api/health"
				if n%2 == 1 {
					method, path = "POST", "/api/no-such-path"
				}
				req, _ := http.NewRequest(method, "http://"+addr+path, strings.NewReader("{}"))
				sent.Add(1)
				why := ""
				if res, err := client.Do(req); err != nil {
					why = err.Error()
				} else {
					body, err := io.ReadAll(res.Body)
					_ = res.Body.Close()
					if err != nil || method == "GET" && !json.Valid(body) || res.StatusCode >= 500 {
						why = fmt.Sprintf("status %d, %v, %.80q", res.StatusCode, err, body)
					}
				}
				if why != "" {
					mu.Lock()
					failed = append(failed, fmt.Sprintf("%s, kept connection %v, after %s: %s", method, i%2 == 1, time.Since(began).Round(time.Millisecond), why))
					mu.Unlock()
				}
			}
		})
	}
	return func() (int64, []string) {
		close(end)
		wg.Wait()
		return sent.Load(), failed
	}
}

// A new version takes over while people use the server: no request fails (TON-405).
func TestNoRequestFailsDuringAReload(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	addr := freeAddr(t)
	p := r.start(addr, r.dsn)
	p.serves()
	stop := visitors(addr)
	for n := 1; n <= 3; n++ {
		p.reload()
		waitFor(t, "the old server to end", func() bool { return strings.Count(p.output(), "exited cleanly") == n })
	}
	sent, failed := stop()
	if len(failed) > 0 {
		t.Errorf("%d of %d requests failed:\n%s", len(failed), sent, strings.Join(failed[:min(len(failed), 10)], "\n"))
	}
	t.Logf("%d requests", sent)
}

// handover starts a reload, waits until the old server has handed over.
func (p *serverProcess) handover() {
	p.t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGUSR2); err != nil {
		p.t.Fatal(err)
	}
	waitFor(p.t, "the handover", func() bool { return strings.Contains(p.output(), "entering drain mode") })
	_, rest, _ := strings.Cut(p.output(), "successor=")
	var next int
	if _, err := fmt.Sscanf(rest, "%d", &next); err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(func() { _ = syscall.Kill(next, syscall.SIGKILL) })
}

// A connection that the old server has accepted gets its answer, also when the request comes only after the
// handover, and is closed after it, so the next request goes to the new server.
func TestAnAcceptedConnectionIsAnsweredAfterTheHandover(t *testing.T) {
	t.Parallel()
	r := newServerRig(t)
	addr := freeAddr(t)
	p := r.start(addr, r.dsn)
	p.serves()
	old := strconv.Itoa(p.cmd.Process.Pid)
	ask := func(c net.Conn, br *bufio.Reader) (string, bool) {
		t.Helper()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		if _, err := io.WriteString(c, "GET /api/health HTTP/1.1\r\nHost: "+addr+"\r\n\r\n"); err != nil {
			return err.Error(), false
		}
		res, err := http.ReadResponse(br, nil)
		if err != nil {
			return err.Error(), false
		}
		defer func() { _ = res.Body.Close() }()
		body, _ := io.ReadAll(res.Body)
		return string(body), res.Close
	}
	conns := map[string]net.Conn{}
	for _, name := range []string{"new", "kept"} {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		conns[name] = c
	}
	readers := map[string]*bufio.Reader{"new": bufio.NewReader(conns["new"]), "kept": bufio.NewReader(conns["kept"])}
	if got, closed := ask(conns["kept"], readers["kept"]); !strings.Contains(got, old) || closed {
		t.Fatalf("before the reload: %q, closed %v", got, closed)
	}
	p.handover()
	time.Sleep(300 * time.Millisecond)
	for name, c := range conns {
		if got, closed := ask(c, readers[name]); !strings.Contains(got, `"pid":`+old) || !closed {
			t.Errorf("%s connection: the answer is %q, closed %v", name, got, closed)
		}
	}
}
