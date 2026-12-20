package main

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// ConnectRelay is an HTTPS CONNECT proxy on the sandbox bridge for a fixed set of hosts
// (e.g. GitHub). It only accepts CONNECT host:443 for allowlisted host names and tunnels them
// through one upstream HTTP proxy. It never dials a target itself, so a sandbox can't use it
// to reach anything internal: the target is always a public name on the allowlist, resolved
// by the upstream proxy.
//
// It logs source, host, status, bytes and duration only. CONNECT carries no path, and the
// TLS stream inside is never read, so tokens in git URLs never reach the log.
type ConnectRelay struct {
	Listen   string
	Upstream *url.URL   // http://proxy:port
	Allow    []string   // exact names, or "*.suffix"
	Subnet   *net.IPNet // allowed sources
}

// E2BD_CONNECT_RELAY=172.31.0.1:18443
// E2BD_CONNECT_UPSTREAM=http://proxy.example.com:8118
// E2BD_CONNECT_ALLOW=github.com,codeload.github.com,*.githubusercontent.com
func parseConnectRelay(listen, upstream, allow string) (*ConnectRelay, error) {
	listen, upstream = strings.TrimSpace(listen), strings.TrimSpace(upstream)
	if listen == "" {
		return nil, nil
	}
	u, err := url.Parse(upstream)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, fmt.Errorf("E2BD_CONNECT_UPSTREAM must be http://host:port, got %q", upstream)
	}
	var hosts []string
	for _, h := range strings.Split(allow, ",") {
		if h = strings.ToLower(strings.TrimSpace(h)); h != "" {
			hosts = append(hosts, h)
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("E2BD_CONNECT_ALLOW is empty")
	}
	return &ConnectRelay{Listen: listen, Upstream: u, Allow: hosts}, nil
}

func (c *ConnectRelay) Port() string { _, p, _ := net.SplitHostPort(c.Listen); return p }

func (c *ConnectRelay) allowed(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if net.ParseIP(host) != nil {
		return false // never by IP: only names on the list
	}
	for _, a := range c.Allow {
		if strings.HasPrefix(a, "*.") {
			if strings.HasSuffix(host, a[1:]) && len(host) > len(a)-1 {
				return true
			}
		} else if host == a {
			return true
		}
	}
	return false
}

func (c *ConnectRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	src := clientIP(r)
	status, host := http.StatusForbidden, ""
	var up, down int64
	defer func() {
		log.Printf("connect-relay src=%s host=%s status=%d up=%d down=%d dur=%s", src, host, status, up, down, time.Since(start).Round(time.Millisecond))
	}()
	if ip := net.ParseIP(src); c.Subnet != nil && (ip == nil || !c.Subnet.Contains(ip)) {
		http.Error(w, "forbidden", status)
		return
	}
	if r.Method != http.MethodConnect {
		host = "(" + r.Method + ")"
		http.Error(w, "only CONNECT to allowed hosts on :443", status)
		return
	}
	h, port, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = "(bad)"
		http.Error(w, "bad target", status)
		return
	}
	host = h
	if port != "443" || !c.allowed(h) {
		host = h + ":" + port
		http.Error(w, "target not allowed", status)
		return
	}
	// Chain through the upstream proxy.
	upc, err := net.DialTimeout("tcp", c.Upstream.Host, 10*time.Second)
	if err != nil {
		status = http.StatusBadGateway
		http.Error(w, "upstream proxy unreachable", status)
		return
	}
	defer upc.Close()
	req := "CONNECT " + h + ":443 HTTP/1.1\r\nHost: " + h + ":443\r\n"
	if c.Upstream.User != nil {
		req += "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(c.Upstream.User.String())) + "\r\n"
	}
	req += "\r\n"
	_ = upc.SetDeadline(time.Now().Add(15 * time.Second))
	if _, err := io.WriteString(upc, req); err != nil {
		status = http.StatusBadGateway
		http.Error(w, "upstream proxy error", status)
		return
	}
	br := bufio.NewReader(upc)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		status = http.StatusBadGateway
		http.Error(w, "upstream proxy error", status)
		return
	}
	if resp.StatusCode != http.StatusOK {
		status = resp.StatusCode
		http.Error(w, "upstream refused", http.StatusBadGateway)
		return
	}
	_ = upc.SetDeadline(time.Time{})
	hj, ok := w.(http.Hijacker)
	if !ok {
		status = http.StatusInternalServerError
		http.Error(w, "no hijack", status)
		return
	}
	cc, cbuf, err := hj.Hijack()
	if err != nil {
		status = http.StatusInternalServerError
		return
	}
	defer cc.Close()
	status = http.StatusOK
	if _, err := io.WriteString(cc, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	// client -> upstream (anything the client already sent sits in cbuf)
	go func() {
		n, _ := io.Copy(upc, io.MultiReader(cbuf.Reader, cc))
		atomic.AddInt64(&up, n)
		if t, ok := upc.(*net.TCPConn); ok {
			_ = t.CloseWrite()
		}
		done <- struct{}{}
	}()
	// upstream -> client (bytes the upstream sent after its 200 sit in br)
	go func() {
		n, _ := io.Copy(cc, br)
		atomic.AddInt64(&down, n)
		if t, ok := cc.(*net.TCPConn); ok {
			_ = t.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	<-done
}

func (c *ConnectRelay) Serve() {
	srv := &http.Server{Addr: c.Listen, Handler: c, ReadHeaderTimeout: 15 * time.Second}
	for {
		log.Printf("connect-relay listening on %s -> %s (allow %s, port 443)", c.Listen, c.Upstream.Host, strings.Join(c.Allow, ","))
		err := srv.ListenAndServe()
		log.Printf("connect-relay %s stopped: %v; retrying", c.Listen, err)
		time.Sleep(2 * time.Second)
	}
}
