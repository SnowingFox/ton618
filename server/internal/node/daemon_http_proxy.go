package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (s *daemonSession) registerProxyCancel(id string, cancel context.CancelFunc) {
	if id == "" {
		return
	}
	s.proxyMu.Lock()
	s.proxyCancels[id] = cancel
	s.proxyMu.Unlock()
}

func (s *daemonSession) unregisterProxyCancel(id string) {
	if id == "" {
		return
	}
	s.proxyMu.Lock()
	delete(s.proxyCancels, id)
	s.proxyMu.Unlock()
}

func (s *daemonSession) cancelProxies() {
	s.proxyMu.Lock()
	cancels := s.proxyCancels
	s.proxyCancels = make(map[string]context.CancelFunc)
	s.proxyMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (s *daemonSession) handleHTTPProxyCancel(f Frame) {
	s.proxyMu.Lock()
	cancel, ok := s.proxyCancels[f.ID]
	delete(s.proxyCancels, f.ID)
	s.proxyMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

func (s *daemonSession) handleHTTPProxy(f Frame, reqCtx context.Context, reqCancel context.CancelFunc) {
	defer func() {
		s.unregisterProxyCancel(f.ID)
		reqCancel()
	}()

	var req ProxyHTTPRequest
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid http_proxy payload: "+err.Error())
		return
	}
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, method, req.URL, bodyReader)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	for k, v := range req.Headers {
		if isHopByHopHeader(k) {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	resp, err := s.client.proxyClient.Do(httpReq)
	if err != nil {
		if reqCtx.Err() == nil {
			s.sendError(f.ID, err.Error())
		}
		return
	}
	defer resp.Body.Close()

	isSSE := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	maxBytes := int64(MaxProxyBodyBytes)
	if isSSE {
		maxBytes = MaxProxySSEBodyBytes
	}
	if resp.ContentLength > maxBytes {
		s.sendError(f.ID, "proxy response body exceeds limit")
		return
	}

	outHeaders := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if isHopByHopHeader(k) || len(vals) == 0 {
			continue
		}
		outHeaders[k] = strings.Join(vals, ", ")
	}

	headFrame, err := marshalFrame(f.ID, FrameHTTPProxyHead, HTTPProxyHeadPayload{
		StatusCode: resp.StatusCode,
		Headers:    outHeaders,
	}, "")
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if err := s.writeFrame(headFrame); err != nil {
		return
	}

	buf := make([]byte, proxyStreamChunkSize)
	var total int64
	var streamErr string

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if total+int64(n) > maxBytes {
				streamErr = "proxy response body exceeds limit"
				break
			}
			total += int64(n)
			chunk := append([]byte(nil), buf[:n]...)
			chunkFrame, mErr := marshalFrame(f.ID, FrameHTTPProxyChunk, HTTPProxyChunkPayload{
				Data: chunk,
			}, "")
			if mErr != nil {
				streamErr = mErr.Error()
				break
			}
			if wErr := s.writeFrame(chunkFrame); wErr != nil {
				return
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				streamErr = readErr.Error()
			}
			break
		}
	}

	if reqCtx.Err() != nil {
		return
	}
	endFrame, err := marshalFrame(f.ID, FrameHTTPProxyEnd, HTTPProxyEndPayload{
		Error: streamErr,
	}, "")
	if err == nil {
		_ = s.writeFrame(endFrame)
	}
}
