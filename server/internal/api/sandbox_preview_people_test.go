package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

// openToEverybody is a person's choice of "Anyone with the link".
func (f *sharingFixture) openToEverybody(id string) {
	f.t.Helper()
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/previews/"+id, map[string]any{"visibility": "link"}); rec.Code != http.StatusOK {
		f.t.Fatalf("open to everybody with the link: %d %s", rec.Code, rec.Body)
	}
}

// portPreviews is a thread whose sandbox runs, with a small app on every port.
type portPreviews struct {
	*sharingFixture
	th       protocol.Thread
	agentTok string
	url      string

	mu   sync.Mutex
	seen []string // what the app was asked, with the headers it got
}

func newPortPreviews(t *testing.T) *portPreviews {
	t.Helper()
	ctx := context.Background()
	f := &portPreviews{sharingFixture: newSharingFixture(t)}
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	provider := e2btest.New(e2btest.Options{APIKey: "e2b_people_test", Desktop: true, PortHandler: func(w http.ResponseWriter, r *http.Request, _ *e2btest.Sandbox, _ int) {
		f.mu.Lock()
		f.seen = append(f.seen, fmt.Sprint(r.Method, " ", r.URL.String(), " ", r.Header))
		f.mu.Unlock()
		switch r.URL.Path {
		case "/ws":
			conn, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			for {
				mt, msg, err := conn.ReadMessage()
				if err != nil || conn.WriteMessage(mt, append([]byte("echo:"), msg...)) != nil {
					return
				}
			}
		case "/login":
			w.Header().Set("Location", "/home")
			w.WriteHeader(http.StatusFound)
		default:
			_, _ = fmt.Fprint(w, "app ", r.Method, " ", r.URL.Path)
		}
	}})
	t.Cleanup(provider.Close)
	drv, err := e2b.New(e2b.Config{APIKey: "e2b_people_test", APIURL: provider.URL, SandboxURL: provider.URL, Template: "ton618-agent", Desktop: "true"})
	if err != nil {
		t.Fatal(err)
	}
	svcID := fmt.Sprintf("svc_people_%d", time.Now().UnixNano())
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "e2b", Enabled: true, Source: "db", Config: json.RawMessage(`{}`), APIKey: "e2b_people_test"}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: svcID, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example", NoPrepare: true,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("other test service")
			}
			return drv, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)
	quotas := DefaultPreviewQuotas()
	quotas.WSPingPeriod = 30 * time.Millisecond
	f.srv.previewLimits = newPreviewLimiter(quotas)

	f.th = f.thread("workspace", false)
	f.must(http.StatusOK, f.creatorTok, http.MethodPatch, "/api/threads/"+f.th.ID, map[string]any{"runOn": "cloud"})
	f.must(http.StatusOK, f.creatorTok, http.MethodPost, "/api/threads/"+f.th.ID+"/sandbox/wake", nil)
	if f.agentTok, err = f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, f.th.ID, "turn-1", "", "", time.Hour); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(f.router)
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *portPreviews) must(want int, tok, method, path string, body any) protocol.SandboxPreview {
	f.t.Helper()
	rec := f.do(tok, f.teamWS.ID, method, path, body)
	if rec.Code != want {
		f.t.Fatalf("%s %s = %d %s, want %d", method, path, rec.Code, rec.Body, want)
	}
	var out protocol.SandboxPreview
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

// expose is `ton preview expose` in the thread's turn.
func (f *portPreviews) expose(body map[string]any) protocol.SandboxPreview {
	f.t.Helper()
	return f.must(http.StatusCreated, f.agentTok, http.MethodPost, "/api/previews", body)
}

func (f *portPreviews) web(u protocol.User) (cookie string) {
	f.t.Helper()
	tok, _, _, err := f.authn.CreateSessionWithKind(context.Background(), f.teamWS.ID, u.ID, "browser", "web")
	if err != nil {
		f.t.Fatal(err)
	}
	return auth.SessionCookie + "=" + tok
}

// browse is one request of a browser. dest is what it loads: document (a tab), iframe, script, empty (fetch).
func (f *portPreviews) browse(method, path, dest, cookie string) *http.Response {
	f.t.Helper()
	req, err := http.NewRequest(method, f.url+path, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.Header.Set("Accept", "*/*")
	if dest == "document" || dest == "iframe" {
		req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	} else {
		req.Header.Set("Origin", "null")
	}
	req.Header.Set("Sec-Fetch-Dest", dest)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	res, err := http.DefaultTransport.RoundTrip(req) // follows no redirect
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = res.Body.Close() })
	assertMandatoryPreviewHeaders(f.t, method+" "+dest, res.Header)
	return res
}

func (f *portPreviews) opens(what, path, dest, cookie string, want int) *http.Response {
	f.t.Helper()
	res := f.browse(http.MethodGet, path, dest, cookie)
	if res.StatusCode != want {
		f.t.Errorf("%s: %d, want %d", what, res.StatusCode, want)
	}
	return res
}

// opened loads the page as a tab or frame does, and returns the address it goes on at.
func (f *portPreviews) opened(id, dest, cookie string) string {
	f.t.Helper()
	at := f.opens("the page", "/sandbox-preview/"+id+"/", dest, cookie, http.StatusTemporaryRedirect).Header.Get("Location")
	if !strings.HasPrefix(at, "/sandbox-preview/"+id+"/"+previewPassPrefix) || !strings.HasSuffix(at, "/") {
		f.t.Fatalf("the page goes on at %q", at)
	}
	return at
}

func TestAPortPreviewIsForThePeopleOfItsThread(t *testing.T) {
	f := newPortPreviews(t)
	for name, tc := range map[string]struct {
		in   map[string]any
		want protocol.SandboxPreviewVisibility
		note bool
	}{
		"a port":                        {map[string]any{"kind": "port", "port": 3000}, "workspace", false},
		"a port for everybody":          {map[string]any{"kind": "port", "port": 3000, "visibility": " LINK "}, "workspace", true},
		"a port for the thread":         {map[string]any{"kind": "port", "port": 3000, "visibility": "workspace"}, "workspace", false},
		"a port for its owner":          {map[string]any{"kind": "port", "port": 3000, "visibility": "private"}, "private", false},
		"a file":                        {map[string]any{"kind": "html", "filePath": "a.html", "html": "<p>"}, "link", false},
		"a file for the thread":         {map[string]any{"kind": "html", "filePath": "a.html", "html": "<p>", "visibility": "workspace"}, "workspace", false},
		"a file for everybody, by name": {map[string]any{"kind": "html", "filePath": "a.html", "html": "<p>", "visibility": "link"}, "link", false},
	} {
		if p := f.expose(tc.in); p.Visibility != tc.want || (p.Note != "") != tc.note {
			t.Errorf("%s: %q with note %q, want %q", name, p.Visibility, p.Note, tc.want)
		}
	}
	f.must(http.StatusBadRequest, f.agentTok, http.MethodPost, "/api/previews", map[string]any{"kind": "port", "port": 3000, "visibility": "public"})

	// A row that names nothing is not open to everybody either.
	for kind, want := range map[protocol.SandboxPreviewKind]protocol.SandboxPreviewVisibility{"port": "workspace", "html": "link"} {
		id, _ := GeneratePreviewToken()
		row, err := f.store.CreateSandboxPreview(f.ctx, db.SandboxPreviewRow{ID: id, WorkspaceID: f.teamWS.ID, ThreadID: f.th.ID, Kind: kind, Port: 3000})
		if err != nil || row.Visibility != want {
			t.Errorf("a %s row without a visibility: %q, %v, want %q", kind, row.Visibility, err, want)
		}
	}

	p := f.expose(map[string]any{"kind": "port", "port": 3000})
	at := "/sandbox-preview/" + p.ID + "/"
	who := func(when string, want map[string]int) {
		t.Helper()
		for name, tok := range map[string]string{"creator": f.creatorTok, "editor": f.editorTok, "viewer": f.viewerTok, "admin": f.adminTok, "outsider": f.outsideTok, "agent": f.agentTok} {
			if rec := f.do(tok, "", http.MethodGet, at, nil); rec.Code != want[name] {
				t.Errorf("%s, %s: %d, want %d", when, name, rec.Code, want[name])
			}
		}
		f.opens(when+", nobody", at, "document", "", http.StatusUnauthorized)
	}
	who("a thread of the workspace", map[string]int{"creator": 200, "editor": 200, "viewer": 200, "admin": 200, "outsider": 404, "agent": 404})
	f.must(http.StatusOK, f.creatorTok, http.MethodPatch, "/api/threads/"+f.th.ID, map[string]any{"visibility": "private"})
	who("a private thread", map[string]int{"creator": 200, "editor": 200, "viewer": 404, "admin": 404, "outsider": 404, "agent": 404})
}

func TestOnlyAPersonOpensAPortToEverybody(t *testing.T) {
	f := newPortPreviews(t)
	p := f.expose(map[string]any{"kind": "port", "port": 3000})
	path, page := "/api/previews/"+p.ID, "/sandbox-preview/"+p.ID+"/"
	link := map[string]any{"visibility": "link"}

	key, err := f.authn.CreateAPIKey(f.ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: f.teamWS.ID, UserID: f.creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "k", Scopes: []auth.Scope{auth.ScopeAll}})
	if err != nil {
		t.Fatal(err)
	}
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, f.teamWS.ID, f.creator.ID, "ton", "cli")
	if err != nil {
		t.Fatal(err)
	}
	captain := f.thread("workspace", true)
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE threads SET captain_id = $1 WHERE id = $2`, captain.ID, f.th.ID); err != nil {
		t.Fatal(err)
	}
	captainTok, err := f.authn.IssueTurnTokenForUser(f.ctx, f.teamWS.ID, f.creator.ID, captain.ID, "turn-c", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		tok  string
		want int
	}{
		"its agent": {f.agentTok, 403}, "its captain's agent": {captainTok, 403}, "an API key of the owner": {key.Secret, 403},
		"the owner's CLI": {cli, 403}, "a viewer": {f.viewerTok, 403}, "an admin": {f.adminTok, 403}, "an outsider": {f.outsideTok, 404},
	} {
		if rec := f.do(tc.tok, "", http.MethodPatch, path, link); rec.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
	}
	acting := httptest.NewRequest(http.MethodPatch, path, strings.NewReader(`{"visibility":"link"}`))
	acting.Header.Set("Authorization", "Bearer "+f.creatorTok)
	acting.Header.Set(ActingThreadHeader, f.th.ID)
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, acting)
	if rec.Code != http.StatusForbidden {
		t.Errorf("a call for an agent's thread: %d %s", rec.Code, rec.Body)
	}
	if row, err := f.store.GetSandboxPreview(f.ctx, p.ID); err != nil || row.Visibility != protocol.SandboxPreviewVisibilityWorkspace {
		t.Fatalf("after the refusals: %q, %v", row.Visibility, err)
	}

	for _, tok := range []string{f.creatorTok, f.editorTok} {
		if got := f.must(http.StatusOK, tok, http.MethodPatch, path, link); got.Visibility != protocol.SandboxPreviewVisibilityLink {
			t.Fatalf("opened to everybody: %q", got.Visibility)
		}
		f.opens("nobody, with the link", page, "document", "", http.StatusOK)
		f.must(http.StatusOK, tok, http.MethodPatch, path, map[string]any{"visibility": "workspace"})
		f.opens("nobody, taken back", page, "document", "", http.StatusUnauthorized)
	}
	for _, body := range []map[string]any{{"visibility": "private"}, {"visibility": ""}, {}} {
		f.must(http.StatusBadRequest, f.creatorTok, http.MethodPatch, path, body)
	}
	file := f.expose(map[string]any{"kind": "html", "filePath": "a.html", "html": "<p>"})
	f.must(http.StatusBadRequest, f.creatorTok, http.MethodPatch, "/api/previews/"+file.ID, map[string]any{"visibility": "workspace"})
	own := f.expose(map[string]any{"kind": "port", "port": 3000, "visibility": "private"})
	f.must(http.StatusNotFound, f.editorTok, http.MethodPatch, "/api/previews/"+own.ID, link)

	// Other threads work on the same disk: the link would open nothing for the others, so it says so.
	live, err := f.store.GetLiveThreadSandbox(f.ctx, f.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(f.ctx, `INSERT INTO cloud_sandbox_members (sandbox_id, thread_id) VALUES ($1, $2)`, live.ID, captain.ID); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, path, link); rec.Code != http.StatusConflict || codeOf(rec) != "sandbox_shared" {
		t.Errorf("a shared sandbox: %d %s", rec.Code, rec.Body)
	}
	f.must(http.StatusOK, f.creatorTok, http.MethodDelete, path, nil)
	f.must(http.StatusNotFound, f.creatorTok, http.MethodPatch, path, map[string]any{"visibility": "workspace"})
}

// The page has no origin of its own, so the browser sends nothing of the person's sign-in with what the page asks for.
func TestThePageOfAPortPreviewLoadsWithItsPass(t *testing.T) {
	f := newPortPreviews(t)
	p := f.expose(map[string]any{"kind": "port", "port": 3000})
	viewer, editor := f.web(f.viewer), f.web(f.editor)

	f.opens("a script without the pass", "/sandbox-preview/"+p.ID+"/a.js", "script", "", http.StatusUnauthorized)
	deep := f.opens("a page further in", "/sandbox-preview/"+p.ID+"/docs/a b?q=1&r=%2F", "document", viewer, http.StatusTemporaryRedirect).Header.Get("Location")
	if !strings.HasSuffix(deep, "/docs/a%20b?q=1&r=%2F") {
		t.Errorf("a page further in goes on at %q", deep)
	}
	var at string
	for _, dest := range []string{"document", "iframe"} {
		at = f.opened(p.ID, dest, viewer)
		f.opens(dest, at, dest, viewer, http.StatusOK)
		for _, what := range []string{"script", "image", "empty"} {
			if res := f.opens(dest+" loads "+what, at+"x", what, "", http.StatusOK); res.Header.Get("Access-Control-Allow-Origin") != "*" {
				t.Errorf("%s loads %s: the page can't read it", dest, what)
			}
		}
		for method, want := range map[string]int{http.MethodPost: http.StatusOK, http.MethodOptions: http.StatusNoContent} {
			if res := f.browse(method, at+"save", "empty", ""); res.StatusCode != want || res.Header.Get("Access-Control-Allow-Origin") != "*" {
				t.Errorf("%s %s: %d", dest, method, res.StatusCode)
			}
		}
	}
	if res := f.browse(http.MethodPost, at+"form", "document", ""); res.StatusCode != http.StatusOK {
		t.Errorf("a form in its own tab: %d", res.StatusCode)
	}
	f.opens("a link in the frame", at+"next", "iframe", "", http.StatusOK)
	if loc := f.browse(http.MethodGet, at+"login", "iframe", "").Header.Get("Location"); loc != at+"home" {
		t.Errorf("the app's own redirect goes to %q, want %q", loc, at+"home")
	}

	socket := func(path string) (*websocket.Conn, error) {
		conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.url, "http")+path, http.Header{"Origin": {"null"}})
		return conn, err
	}
	if _, err := socket("/sandbox-preview/" + p.ID + "/ws"); err == nil {
		t.Error("a socket opened without the pass")
	}
	conn, err := socket(at + "ws")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.WriteMessage(websocket.TextMessage, []byte("hi"))
	if _, got, err := conn.ReadMessage(); err != nil || string(got) != "echo:hi" {
		t.Fatalf("the socket says %q, %v", got, err)
	}

	// The app behind it learns neither the pass nor the sign-in.
	f.mu.Lock()
	for _, line := range f.seen {
		if strings.Contains(line, previewPassPrefix) || strings.Contains(line, auth.SessionPrefix) {
			t.Errorf("the app was told %s", line)
		}
	}
	f.mu.Unlock()

	// The address in the address bar is of no use to somebody else.
	if to := f.opens("nobody opens the address", at, "document", "", http.StatusTemporaryRedirect).Header.Get("Location"); to != "/sandbox-preview/"+p.ID+"/" {
		t.Errorf("nobody goes on at %q", to)
	}
	f.opens("somebody else opens the address", at, "document", editor, http.StatusTemporaryRedirect)
	f.opens("somebody else, with their own pass", f.opened(p.ID, "document", editor), "document", editor, http.StatusOK)

	// Only for this preview, unchanged and in time.
	other := f.expose(map[string]any{"kind": "port", "port": 3000})
	f.opens("another preview", strings.Replace(at, p.ID, other.ID, 1)+"x", "script", "", http.StatusUnauthorized)
	broken := []byte(at)
	broken[len(at)-12] ^= 1
	f.opens("a changed pass", (&url.URL{Path: string(broken)}).String()+"x", "script", "", http.StatusUnauthorized)
	old, err := f.authn.SealPreviewPass(p.ID, auth.PreviewPass{UserID: f.viewer.ID, SessionSID: "x", Expires: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	f.opens("an old pass", "/sandbox-preview/"+p.ID+"/"+previewPassPrefix+old+"/x", "script", "", http.StatusUnauthorized)

	// It ends with the sign-in, and with the right to open the thread. So does an open socket.
	leaving := f.web(f.viewer)
	gone := f.opened(p.ID, "iframe", leaving)
	if err := f.store.RevokeSession(f.ctx, auth.HashSecret(strings.TrimPrefix(leaving, auth.SessionCookie+"=")), time.Now()); err != nil {
		t.Fatal(err)
	}
	f.opens("signed out", gone+"x", "script", "", http.StatusUnauthorized)
	f.opens("the other sign-in of the same person", at+"x", "script", "", http.StatusOK)
	f.must(http.StatusOK, f.creatorTok, http.MethodPatch, "/api/threads/"+f.th.ID, map[string]any{"visibility": "private"})
	f.opens("no longer in the thread", at+"x", "script", "", http.StatusNotFound)
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Errorf("the socket stayed open: %v", err)
	}
}

// A socket that somebody opened with the link alone ends when the link opens nothing any more.
func TestTakingTheLinkBackEndsOpenSockets(t *testing.T) {
	f := newPortPreviews(t)
	p := f.expose(map[string]any{"kind": "port", "port": 3000})
	f.openToEverybody(p.ID)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.url, "http")+"/sandbox-preview/"+p.ID+"/ws", http.Header{"Origin": {"null"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	f.must(http.StatusOK, f.creatorTok, http.MethodPatch, "/api/previews/"+p.ID, map[string]any{"visibility": "workspace"})
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Errorf("the socket stayed open: %v", err)
	}
}
