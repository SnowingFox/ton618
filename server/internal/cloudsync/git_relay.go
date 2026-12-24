package cloudsync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githttp"
)

// gitRelay lets the server's own git talk to one repository of a Git host. git gets an address on this computer and no
// credential; the relay adds it, with the client that keeps to the server's rules for hosts. Nothing outside of this
// process learns the address, and it ends with the save.
type gitRelay struct {
	host   Host
	prefix string
	url    string
	srv    *http.Server
	limit  int64

	mu      sync.Mutex
	root    string // of the repository at the host, as its last answer named it (a renamed one redirects)
	writes  bool   // a push may go through now
	read    int64  // bytes from the host
	refused error  // the last answer that was a no, in words that a push refusal is known by
}

// Host is a repository at a Git host with the credential of the person whose work is saved.
type Host struct {
	Root             string // https address, with .git
	Username, Secret string
	Client           *http.Client
}

var errTooMuch = errors.New("the repository is too large to save from the server")

func newGitRelay(h Host, limit int64) (*gitRelay, error) {
	secret := make([]byte, 24)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g := &gitRelay{host: h, root: strings.TrimRight(h.Root, "/"), prefix: "/" + hex.EncodeToString(secret) + ".git", limit: limit}
	g.url = "http://" + l.Addr().String() + g.prefix
	g.srv = &http.Server{Handler: http.HandlerFunc(g.serve), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = g.srv.Serve(l) }()
	return g, nil
}

func (g *gitRelay) close() { _ = g.srv.Close() }

func (g *gitRelay) allowWrites(yes bool) {
	g.mu.Lock()
	g.writes = yes
	g.mu.Unlock()
}

// why is what the host refused since the last call, or err.
func (g *gitRelay) why(err error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	refused := g.refused
	g.refused = nil
	if err == nil || refused == nil {
		return err
	}
	return fmt.Errorf("%w: %w", refused, err)
}

func (g *gitRelay) serve(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, g.prefix)
	service := strings.TrimPrefix(path, "/")
	query := ""
	if path == "/info/refs" {
		service = r.URL.Query().Get("service")
		query = "?service=" + service
	}
	g.mu.Lock()
	root, writes := g.root, g.writes
	g.mu.Unlock()
	want := http.MethodPost
	if query != "" {
		want = http.MethodGet
	}
	if !ok || r.Method != want || service != "git-upload-pack" && !(service == "git-receive-pack" && writes) {
		http.NotFound(w, r)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, root+path+query, r.Body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadGateway)
		return
	}
	req.ContentLength = r.ContentLength
	for _, h := range []string{"Accept", "Accept-Encoding", "Content-Type", "Content-Encoding", "Git-Protocol", "User-Agent"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	if g.host.Secret != "" {
		req.SetBasicAuth(g.host.Username, g.host.Secret)
	}
	res, err := g.host.Client.Do(req)
	if err != nil {
		g.note(errors.New("the Git host didn't answer"))
		http.Error(w, "the Git host didn't answer", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if query != "" && res.StatusCode == http.StatusOK && res.Request != nil && res.Request.URL != nil {
		at := *res.Request.URL
		at.RawQuery = ""
		if moved, ok := strings.CutSuffix(at.String(), "/info/refs"); ok {
			g.mu.Lock()
			g.root = moved
			g.mu.Unlock()
		}
	}
	status := res.StatusCode
	if status != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		if githttp.Limited(status, res.Header, string(text)) {
			status = http.StatusTooManyRequests
		}
		g.note(fmt.Errorf("the requested URL returned error: %d", status))
		if status == http.StatusUnauthorized {
			status = http.StatusForbidden // git would ask somebody for a password
		}
		http.Error(w, "refused", status)
		return
	}
	for _, h := range []string{"Content-Type", "Content-Encoding", "Cache-Control"} {
		if v := res.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(status)
	if err := g.copy(w, res.Body); err != nil {
		g.note(err)
		panic(http.ErrAbortHandler) // git must not take a cut answer for a whole one
	}
}

func (g *gitRelay) note(err error) {
	g.mu.Lock()
	g.refused = err
	g.mu.Unlock()
}

func (g *gitRelay) copy(w http.ResponseWriter, from io.Reader) error {
	flush, _ := w.(http.Flusher)
	buf := make([]byte, 64<<10)
	for {
		n, err := from.Read(buf)
		g.mu.Lock()
		g.read += int64(n)
		over := g.read > g.limit
		g.mu.Unlock()
		if over {
			return errTooMuch
		}
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			if flush != nil {
				flush.Flush()
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return err
			}
			return errors.New("the Git host's answer was cut")
		}
	}
}
