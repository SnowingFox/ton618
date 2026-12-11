package node

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRemoteProxyHTTP_TrueSSEStreaming(t *testing.T) {
	allowChunk2 := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-allowChunk2:
		default:
			close(allowChunk2)
		}
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)

		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Errorf("ResponseWriter does not implement http.Flusher")
			return
		}

		_, _ = io.WriteString(w, "data: chunk-1\n\n")
		flusher.Flush()

		select {
		case <-allowChunk2:
		case <-r.Context().Done():
			return
		}

		_, _ = io.WriteString(w, "data: chunk-2\n\n")
		flusher.Flush()
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-stream"})
	rt, ok := tn.hub.GetNode("daemon-sse-stream")
	if !ok {
		t.Fatalf("expected daemon-sse-stream in hub")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	resp, err := rt.ProxyHTTP(ctx, ProxyHTTPRequest{
		Method:  http.MethodPost,
		URL:     upstream.URL + "/v1/messages",
		Headers: map[string]string{"Content-Type": "application/json"},
		Body:    []byte(`{"stream":true}`),
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if resp.Stream == nil {
		t.Fatalf("expected non-nil resp.Stream for streamed remote proxy")
	}
	defer resp.Stream.Close()

	if ct := resp.Headers["Content-Type"]; !strings.Contains(strings.ToLower(ct), "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	reader := bufio.NewReader(resp.Stream)

	// Read chunk 1 BEFORE releasing allowChunk2 — proves true streaming, not buffered io.ReadAll.
	chunk1Ch := make(chan string, 1)
	chunk1ErrCh := make(chan error, 1)
	go func() {
		line1, err := reader.ReadString('\n')
		if err != nil {
			chunk1ErrCh <- err
			return
		}
		line2, err := reader.ReadString('\n')
		if err != nil {
			chunk1ErrCh <- err
			return
		}
		chunk1Ch <- line1 + line2
	}()

	select {
	case err := <-chunk1ErrCh:
		t.Fatalf("reading chunk 1 failed: %v", err)
	case got := <-chunk1Ch:
		if got != "data: chunk-1\n\n" {
			t.Fatalf("chunk 1 = %q, want %q", got, "data: chunk-1\n\n")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for chunk 1 before upstream sent chunk 2 (response appears buffered)")
	}

	// Now unblock chunk 2 on the upstream server and verify the rest of the stream arrives cleanly.
	close(allowChunk2)

	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("reading chunk 2 failed: %v", err)
	}
	if string(rest) != "data: chunk-2\n\n" {
		t.Fatalf("chunk 2 = %q, want %q", string(rest), "data: chunk-2\n\n")
	}
}

func TestRemoteProxyHTTP_CancelAbortsUpstream(t *testing.T) {
	upstreamCanceled := make(chan struct{})
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: hello\n\n")
		flusher.Flush()

		select {
		case <-r.Context().Done():
			close(upstreamCanceled)
		case <-testDone:
		}
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-cancel"})
	rt, _ := tn.hub.GetNode("daemon-sse-cancel")

	reqCtx, reqCancel := context.WithCancel(context.Background())
	defer reqCancel()

	resp, err := rt.ProxyHTTP(reqCtx, ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/stream",
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if resp.Stream == nil {
		t.Fatalf("expected non-nil resp.Stream")
	}
	defer resp.Stream.Close()

	buf := make([]byte, 64)
	n, err := resp.Stream.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "data: hello") {
		t.Fatalf("initial stream read = (%q, %v), want data: hello", string(buf[:n]), err)
	}

	// Cancel caller context and verify upstream HTTP request on daemon side is aborted.
	reqCancel()

	select {
	case <-upstreamCanceled:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for upstream HTTP request to cancel after caller context cancellation")
	}

	readErrCh := make(chan error, 1)
	go func() {
		_, rErr := resp.Stream.Read(buf)
		readErrCh <- rErr
	}()
	select {
	case rErr := <-readErrCh:
		if !errors.Is(rErr, context.Canceled) {
			t.Fatalf("post-cancel Read error = %v, want context.Canceled", rErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("post-cancel Read blocked instead of unblocking")
	}
}

func TestRemoteProxyHTTP_EarlyStreamCloseAbortsUpstream(t *testing.T) {
	upstreamCanceled := make(chan struct{})
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: open\n\n")
		flusher.Flush()

		select {
		case <-r.Context().Done():
			close(upstreamCanceled)
		case <-testDone:
		}
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-early-close"})
	rt, _ := tn.hub.GetNode("daemon-sse-early-close")

	resp, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/stream",
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if resp.Stream == nil {
		t.Fatalf("expected non-nil resp.Stream")
	}

	buf := make([]byte, 64)
	if _, err := resp.Stream.Read(buf); err != nil {
		t.Fatalf("initial stream read failed: %v", err)
	}

	if err := resp.Stream.Close(); err != nil {
		t.Fatalf("Stream.Close failed: %v", err)
	}

	select {
	case <-upstreamCanceled:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for upstream cancellation after early Stream.Close")
	}
}

func TestRemoteProxyHTTP_CancelBeforeHeadersAbortsUpstream(t *testing.T) {
	upstreamStarted := make(chan struct{})
	upstreamCanceled := make(chan struct{})
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(upstreamStarted)
		select {
		case <-r.Context().Done():
			close(upstreamCanceled)
		case <-testDone:
		}
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-cancel-head"})
	rt, _ := tn.hub.GetNode("daemon-sse-cancel-head")

	reqCtx, reqCancel := context.WithCancel(context.Background())
	defer reqCancel()

	errCh := make(chan error, 1)
	go func() {
		_, err := rt.ProxyHTTP(reqCtx, ProxyHTTPRequest{
			Method: http.MethodGet,
			URL:    upstream.URL + "/v1/slow-headers",
		})
		errCh <- err
	}()

	select {
	case <-upstreamStarted:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for upstream request to start")
	}

	reqCancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ProxyHTTP error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("ProxyHTTP did not return promptly after context cancel")
	}

	select {
	case <-upstreamCanceled:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for upstream cancel before headers")
	}
}

func TestRemoteProxyHTTP_DisconnectUnblocksOpenPipe(t *testing.T) {
	upstreamCanceled := make(chan struct{})
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: before-drop\n\n")
		flusher.Flush()

		select {
		case <-r.Context().Done():
			close(upstreamCanceled)
		case <-testDone:
		}
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-disconnect"})
	rt, _ := tn.hub.GetNode("daemon-sse-disconnect")

	resp, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/stream",
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if resp.Stream == nil {
		t.Fatalf("expected non-nil resp.Stream")
	}
	defer resp.Stream.Close()

	buf := make([]byte, 64)
	n, err := resp.Stream.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "before-drop") {
		t.Fatalf("initial stream read = (%q, %v)", string(buf[:n]), err)
	}

	readErrCh := make(chan error, 1)
	go func() {
		_, rErr := resp.Stream.Read(buf)
		readErrCh <- rErr
	}()

	tn.hub.Disconnect("daemon-sse-disconnect")

	select {
	case rErr := <-readErrCh:
		if rErr == nil || !strings.Contains(rErr.Error(), "disconnected") {
			t.Fatalf("Read error after WS disconnect = %v, want disconnected error", rErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("Read remained blocked after WS disconnect")
	}

	select {
	case <-upstreamCanceled:
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not cancel upstream proxy request on session teardown")
	}
}

func TestRemoteProxyHTTP_LegacyDaemonBackwardCompat(t *testing.T) {
	hub := NewNodeHub("default", nil)
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleNodeWS))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	regFrame, _ := marshalFrame("reg-1", FrameNodeRegister, RegisterPayload{
		NodeID: "legacy-daemon-1",
		Name:   "Legacy Daemon",
	}, "")
	if err := conn.WriteJSON(regFrame); err != nil {
		t.Fatalf("send register: %v", err)
	}
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil || ack.Type != FrameNodeRegistered {
		t.Fatalf("read register ack: frame=%+v err=%v", ack, err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			var f Frame
			if err := conn.ReadJSON(&f); err != nil {
				return
			}
			switch f.Type {
			case FramePing:
				_ = conn.WriteJSON(Frame{ID: f.ID, Type: FramePong})
			case FrameHTTPProxy:
				var req ProxyHTTPRequest
				_ = json.Unmarshal(f.Payload, &req)
				out, _ := marshalFrame(f.ID, FrameHTTPProxyResult, ProxyHTTPResponse{
					StatusCode: http.StatusOK,
					Headers:    map[string]string{"Content-Type": "application/json"},
					Body:       []byte(`{"legacy":true}`),
				}, "")
				_ = conn.WriteJSON(out)
			}
		}
	}()

	waitFor(t, "legacy daemon registration", 3*time.Second, func() bool {
		_, ok := hub.GetNode("legacy-daemon-1")
		return ok
	})

	rt, _ := hub.GetNode("legacy-daemon-1")
	resp, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    "http://127.0.0.1:9999/v1/models",
	})
	if err != nil {
		t.Fatalf("legacy ProxyHTTP failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK || resp.Stream != nil || string(resp.Body) != `{"legacy":true}` {
		t.Fatalf("unexpected legacy response: %+v", resp)
	}

	_ = conn.Close()
	<-done
}

func TestRemoteProxyHTTP_UpstreamErrorMidStreamPropagates(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("ResponseWriter does not implement http.Hijacker")
			return
		}
		conn, bufw, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack failed: %v", err)
			return
		}
		// Declare 100 bytes, send only 5 bytes, then abruptly close TCP so daemon sees io.ErrUnexpectedEOF.
		_, _ = bufw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nContent-Length: 100\r\n\r\nhello")
		_ = bufw.Flush()
		_ = conn.Close()
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-err-mid"})
	rt, _ := tn.hub.GetNode("daemon-sse-err-mid")

	resp, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/truncated",
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if resp.Stream == nil {
		t.Fatalf("expected non-nil resp.Stream")
	}
	defer resp.Stream.Close()

	data, err := io.ReadAll(resp.Stream)
	if err == nil {
		t.Fatalf("expected error on truncated upstream body, got nil (data=%q)", string(data))
	}
	if string(data) != "hello" {
		t.Fatalf("partial data before error = %q, want %q", string(data), "hello")
	}
}

func TestRemoteProxyHTTP_NonSSEBodyLimitRejected(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Errorf("ResponseWriter does not implement http.Hijacker")
			return
		}
		conn, bufw, err := hj.Hijack()
		if err != nil {
			t.Errorf("hijack failed: %v", err)
			return
		}
		// Advertise Content-Length > MaxProxyBodyBytes (32 MiB) for a non-SSE response.
		_, _ = bufw.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 67108864\r\n\r\n")
		_ = bufw.Flush()
		_ = conn.Close()
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-proxy-limit"})
	rt, _ := tn.hub.GetNode("daemon-proxy-limit")

	_, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/huge",
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("expected exceeds limit error, got %v", err)
	}
}

func TestRemoteProxyHTTP_DisconnectWhileWriteBlockedUnblocksCleanly(t *testing.T) {
	chunk2Sent := make(chan struct{})
	upstreamCanceled := make(chan struct{})
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: c1\n\n")
		flusher.Flush()
		_, _ = io.WriteString(w, "data: c2\n\n")
		flusher.Flush()
		close(chunk2Sent)

		select {
		case <-r.Context().Done():
			close(upstreamCanceled)
		case <-testDone:
		}
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-sse-write-blocked"})
	rt, _ := tn.hub.GetNode("daemon-sse-write-blocked")

	resp, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/stream",
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if resp.Stream == nil {
		t.Fatalf("expected non-nil resp.Stream")
	}
	defer resp.Stream.Close()

	// Wait until upstream has flushed both chunks without reading from resp.Stream yet,
	// so the server pump goroutine is blocked in pw.Write waiting on the reader.
	select {
	case <-chunk2Sent:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for chunks to flush")
	}
	time.Sleep(20 * time.Millisecond)

	// Disconnect WS: pump must unblock from pw.Write and close pipe with disconnect error.
	tn.hub.Disconnect("daemon-sse-write-blocked")

	_, err = io.ReadAll(resp.Stream)
	if err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("ReadAll after disconnect = %v, want disconnected error", err)
	}

	select {
	case <-upstreamCanceled:
	case <-time.After(3 * time.Second):
		t.Fatalf("upstream request was not cancelled on disconnect")
	}
}
