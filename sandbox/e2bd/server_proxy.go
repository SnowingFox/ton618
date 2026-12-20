package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
)

var envdInternalPaths = map[string]bool{
	"/collapse": true, "/freeze": true, "/fsfreeze": true, "/fsthaw": true,
	"/init": true, "/memory/reclaim": true, "/unfreeze": true, "/upgrade": true,
}

func (s *Server) proxySandbox(w http.ResponseWriter, r *http.Request, id string, port int) {
	notFound := func() {
		writeJSON(w, http.StatusBadGateway, map[string]any{"sandboxId": id, "message": "The sandbox was not found", "code": 502})
	}
	if port == envdPort && envdInternalPaths[r.URL.Path] {
		writeJSON(w, http.StatusForbidden, map[string]any{"sandboxId": id, "message": "This route is not available", "code": 403})
		return
	}
	sb, ok := s.m.Get(id)
	if !ok {
		notFound()
		return
	}
	if sb.State == "paused" {
		if !sb.AutoResume {
			notFound()
			return
		}
		var aerr *APIError
		sb, _, aerr = s.m.Resume(r.Context(), id, 300, false)
		if aerr != nil {
			notFound()
			return
		}
	}
	if sb.IP == "" {
		notFound()
		return
	}
	if port != envdPort && sb.TrafficTok != "" {
		got := r.Header.Get("e2b-traffic-access-token")
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(sb.TrafficTok)) != 1 {
			writeJSON(w, http.StatusForbidden, map[string]any{"sandboxId": id, "message": "Missing or invalid traffic access token (header e2b-traffic-access-token)", "code": 403})
			return
		}
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort(sb.IP, strconv.Itoa(port))}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Del("e2b-traffic-access-token")
			pr.Out.Header.Del("X-Api-Key")
			pr.SetXForwarded()
		},
		Transport:     s.sbxTr,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			var op *net.OpError
			if errors.As(err, &op) && op.Op == "dial" {
				if _, still := s.m.Get(id); !still {
					notFound()
					return
				}
				writeJSON(w, http.StatusBadGateway, map[string]any{"sandboxId": id, "message": "The sandbox is running but port is not open", "port": port, "code": 502})
				return
			}
			log.Printf("proxy rid=%s sandbox=%s port=%d error: %v", r.Header.Get("X-Request-Id"), id, port, err)
			writeJSON(w, http.StatusBadGateway, map[string]any{"sandboxId": id, "message": fmt.Sprintf("the connection to sandbox %s ended with an error", id), "code": 502})
		},
	}
	_ = http.NewResponseController(w).EnableFullDuplex()
	rp.ServeHTTP(w, r)
}
