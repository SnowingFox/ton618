package main

import (
	"bytes"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Relay is a reverse proxy that listens on the sandbox bridge and forwards to
// exactly one upstream (e.g. the ton618 server or a package mirror). Sandboxes
// cannot reach private addresses, so this is their only way to an internal
// service, and it can reach nothing else: the Host header is forced to the upstream's.
type Relay struct {
	Listen   string // ip:port on the bridge
	Upstream *url.URL
	Subnet   *net.IPNet // only these sources may connect
	Prefixes []string   // allowed path prefixes; empty = all
	ReadOnly bool       // only GET and HEAD
	// RewriteBody replaces the upstream's own base URL in text responses with the
	// relay's, so registry metadata (npm tarball URLs) points back through the relay.
	RewriteBody bool
	Public      string // base URL sandboxes use for this relay, e.g. http://172.31.0.1:18873
}

func (r Relay) allowed(path string) bool {
	if len(r.Prefixes) == 0 {
		return true
	}
	for _, p := range r.Prefixes {
		if path == p || strings.HasPrefix(path, strings.TrimSuffix(p, "*")) && strings.HasSuffix(p, "*") {
			return true
		}
	}
	return false
}

// E2BD_RELAYS="172.31.0.1:18618=https://ton618.example.com"
func parseRelays(s string) []Relay {
	var out []Relay
	for _, kv := range strings.Split(s, ",") {
		kv = strings.TrimSpace(kv)
		if kv == "" {
			continue
		}
		l, u, ok := strings.Cut(kv, "=")
		if !ok {
			log.Printf("relay: bad entry %q", kv)
			continue
		}
		parts := strings.Split(strings.TrimSpace(u), "|")
		pu, err := url.Parse(parts[0])
		if err != nil || pu.Host == "" {
			log.Printf("relay: bad upstream %q", u)
			continue
		}
		r := Relay{Listen: strings.TrimSpace(l), Upstream: pu, Public: "http://" + strings.TrimSpace(l)}
		for _, o := range parts[1:] {
			switch {
			case o == "ro":
				r.ReadOnly = true
			case o == "rewrite":
				r.RewriteBody = true
			case strings.HasPrefix(o, "paths="):
				r.Prefixes = strings.Split(strings.TrimPrefix(o, "paths="), ";")
			}
		}
		out = append(out, r)
	}
	return out
}

func (r Relay) Port() string {
	_, p, _ := net.SplitHostPort(r.Listen)
	return p
}

func (r Relay) Serve() {
	tr := &http.Transport{
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:     &tls.Config{ServerName: r.Upstream.Hostname(), MinVersion: tls.VersionTLS12},
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 256,
		IdleConnTimeout:     90 * time.Second,
		ForceAttemptHTTP2:   false,
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(r.Upstream)
			pr.Out.Host = r.Upstream.Host
			pr.Out.Header.Del("Forwarded")
			pr.Out.Header.Del("X-Forwarded-For")
			pr.Out.Header.Del("X-Forwarded-Host")
			pr.Out.Header.Del("X-Real-Ip")
			pr.Out.Header.Set("X-Forwarded-Proto", "https")
			if r.RewriteBody {
				// Plain bodies only, so the rewrite below sees text.
				pr.Out.Header.Set("Accept-Encoding", "identity")
			}
			// The Origin a WebSocket client sends must match the server's public URL.
			if o := pr.In.Header.Get("Origin"); o != "" {
				pr.Out.Header.Set("Origin", r.Upstream.Scheme+"://"+r.Upstream.Host)
			}
		},
		Transport:      tr,
		FlushInterval:  -1,
		ModifyResponse: r.modify,
		ErrorHandler: func(w http.ResponseWriter, req *http.Request, err error) {
			log.Printf("relay %s -> %s: %v", r.Listen, r.Upstream.Host, err)
			http.Error(w, "relay upstream unavailable", http.StatusBadGateway)
		},
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start := time.Now()
		if ip := net.ParseIP(clientIP(req)); r.Subnet != nil && (ip == nil || !r.Subnet.Contains(ip)) {
			http.Error(w, "forbidden", http.StatusForbidden)
			log.Printf("relay refused src=%s (not on the sandbox network)", clientIP(req))
			return
		}
		if r.ReadOnly && req.Method != http.MethodGet && req.Method != http.MethodHead {
			http.Error(w, "read-only relay", http.StatusMethodNotAllowed)
			log.Printf("relay %s refused src=%s method=%s (read-only)", r.Listen, clientIP(req), req.Method)
			return
		}
		if !r.allowed(req.URL.Path) {
			http.Error(w, "not found", http.StatusNotFound)
			log.Printf("relay refused src=%s path=%s (not allowed)", clientIP(req), req.URL.Path)
			return
		}
		sw := &statusWriter{ResponseWriter: w}
		_ = http.NewResponseController(w).EnableFullDuplex()
		rp.ServeHTTP(sw, req)
		log.Printf("relay src=%s method=%s path=%s status=%d dur=%s", clientIP(req), req.Method, req.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
	})
	srv := &http.Server{Addr: r.Listen, Handler: h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 620 * time.Second}
	for {
		log.Printf("relay listening on %s -> %s", r.Listen, r.Upstream)
		err := srv.ListenAndServe()
		log.Printf("relay %s stopped: %v; retrying", r.Listen, err)
		time.Sleep(2 * time.Second)
	}
}

// modify rewrites the upstream base URL in JSON/text bodies to the relay's own,
// and in Location headers, so clients keep coming back through the relay.
func (r Relay) modify(resp *http.Response) error {
	if !r.RewriteBody {
		return nil
	}
	up := r.Upstream.Scheme + "://" + r.Upstream.Host
	if loc := resp.Header.Get("Location"); strings.HasPrefix(loc, up) {
		resp.Header.Set("Location", r.Public+strings.TrimPrefix(loc, up))
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.Contains(ct, "json") && !strings.HasPrefix(ct, "text/") {
		return nil
	}
	if resp.Header.Get("Content-Encoding") != "" {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return err
	}
	resp.Body.Close()
	b = bytes.ReplaceAll(b, []byte(up), []byte(r.Public))
	resp.Body = io.NopCloser(bytes.NewReader(b))
	resp.ContentLength = int64(len(b))
	resp.Header.Set("Content-Length", strconv.Itoa(len(b)))
	resp.Header.Del("ETag")
	return nil
}
