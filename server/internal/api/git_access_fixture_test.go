package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// gitPeople is one workspace whose members differ in what they reach (TON-371): ada pushes to
// acme/api, bob only reads it, eve is connected without access, and dan never connected.
type gitPeople struct {
	t       *testing.T
	ctx     context.Context
	store   *db.DB
	gh      *githubstub.GitHub
	app     githubapp.Options // the server's GitHub App, at gh
	sink    *isoTelemetrySink
	srv     *Server
	router  http.Handler
	authSvc *auth.Service
	coord   *turn.Coordinator
	ws      string
	ada     string
	bob     string
	eve     string
	dan     string
	peer    *livePeer
	target  string // a shared computer in ws
	secret  string // local mode: the owner's local secret
}

func newGitPeople(t *testing.T) *gitPeople { return newGitPeopleMode(t, "jwt") }

// newGitPeopleMode is newGitPeople in an auth mode. In "local" ada owns the server.
func newGitPeopleMode(t *testing.T, mode string) *gitPeople {
	t.Helper()
	store := openAPITestDB(t)
	sfx := uuid.NewString()[:8]
	f := &gitPeople{t: t, ctx: context.Background(), store: store, sink: &isoTelemetrySink{}, ws: "gp-" + sfx,
		ada: "ada-" + sfx, bob: "bob-" + sfx, eve: "eve-" + sfx, dan: "dan-" + sfx}
	mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, f.ws)
	people := map[string]string{f.ada: "Ada", f.bob: "Bob", f.eve: "Eve", f.dan: "Dan"}
	ids := make([]string, 0, len(people))
	for id, name := range people {
		ids = append(ids, id)
		role := "member"
		if id == f.ada {
			role = "owner"
		}
		mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, $4, $5)`, id, f.ws, id+"@example.com", name, role)
		if err := store.AddWorkspaceMember(f.ctx, f.ws, id, role); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, ids)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, f.ws)
	})

	var platform *githubapp.Platform
	f.gh, platform, f.app = stubGitHub(t, store, f.sink, mode == "jwt")

	cfg := config.Load()
	cfg.AuthMode, cfg.PublicURL, cfg.AllowedOrigins = mode, "", ""
	opts := auth.Options{}
	if mode == "local" {
		f.secret = "ton_ls_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		opts = auth.Options{LocalSecret: f.secret, LocalWorkspaceID: f.ws, LocalUserID: f.ada}
	}
	f.authSvc = auth.NewService(store, kv.NewMemory(), cfg, opts)
	f.coord = turn.NewCoordinator(store, node.NewNodeHub(f.ws, nil), harness.NewRegistry(nil), nil, nil)
	f.srv = NewServer(Dependencies{Config: cfg, DB: store, Auth: f.authSvc, KV: kv.NewMemory(), GitHub: platform, Coordinator: f.coord, Telemetry: f.sink})
	gstore := grants.NewStore(store, grants.StoreOptions{})
	gstore.RegisterConnector(grants.NewGitHubConnector(grants.NoHostGitHubResolver))
	f.srv.grants = grants.NewBroker(gstore, grants.BrokerOptions{Telemetry: f.sink})
	f.router = f.srv.Router()
	f.peer = &livePeer{live: map[string]string{}}
	f.coord.SetPeerProxy(f.peer)
	f.target = "gp-tg-" + sfx
	mustExecAPI(t, store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'shared')`, "gp-n-"+sfx, f.ws)
	mustExecAPI(t, store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 'shared', 'local')`, f.target, f.ws, "gp-n-"+sfx)

	gl := httptest.NewServer(http.HandlerFunc(gitLabStub))
	t.Cleanup(gl.Close)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{GitHub: platform,
		Policy: githost.DialPolicy{AllowAllForTests: true}, BaseURL: func(string) string { return gl.URL }}))

	connectGitHubAs(t, f.gh, platform, f.ws, f.ada, "ada-gh", 201)
	connectGitHubAs(t, f.gh, platform, f.ws, f.bob, "bob-gh", 202)
	connectGitHubAs(t, f.gh, platform, f.ws, f.eve, "eve-gh", 203)
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write, "bob-gh": githubstub.Read},
		Files: map[string]string{"README.md": "# Private readme", "secret.txt": "private file"}, Issues: []string{"Private issue"}})
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/web", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write, "bob-gh": githubstub.Write}})
	f.gh.SetRepo(githubstub.Repo{FullName: "open/tool"})
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	return f
}

// stubGitHub serves githubstub and returns the server's GitHub App talking to it.
func stubGitHub(t *testing.T, store *db.DB, sink telemetry.Sink, multiTenant bool) (*githubstub.GitHub, *githubapp.Platform, githubapp.Options) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	gh := githubstub.New(&k.PublicKey)
	srv := httptest.NewServer(gh.Handler())
	t.Cleanup(srv.Close)
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	opts := githubapp.Options{DB: store, Secrets: box, APIBaseURL: srv.URL, WebBaseURL: srv.URL, Telemetry: sink, MultiTenant: multiTenant,
		App: &githubapp.StaticApp{AppID: 5, Slug: "ton618", ClientID: gh.ClientID, ClientSecret: gh.ClientSecret, PrivateKeyPEM: pemText, WebhookSecret: "hook"}}
	return gh, githubapp.New(opts), opts
}

// connectGitHubAs connects a ton618 user's GitHub account.
func connectGitHubAs(t *testing.T, gh *githubstub.GitHub, platform *githubapp.Platform, ws, userID, login string, id int64) {
	t.Helper()
	gh.AddUser(login, id)
	access, refresh := gh.IssueUserToken(login, 8*time.Hour)
	exp := time.Now().Add(8 * time.Hour)
	if err := platform.SaveUserToken(context.Background(), ws, userID, githubapp.GitHubUser{ID: id, Login: login},
		githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
		t.Fatal(err)
	}
}

// connectGitHub gives a sharing fixture's server a GitHub App and connects one person.
func (f *sharingFixture) connectGitHub(t *testing.T, userID, login string) *githubstub.GitHub {
	t.Helper()
	gh, platform, _ := stubGitHub(t, f.store, telemetry.NoopSink{}, true)
	f.srv.github = platform
	connectGitHubAs(t, gh, platform, f.teamWS.ID, userID, login, 301)
	return gh
}

// gitLabStub is another Git host: team/app is private and only forgeToken reaches it; team/open is public.
func gitLabStub(w http.ResponseWriter, r *http.Request) {
	_, token, _ := r.BasicAuth()
	switch {
	case strings.Contains(r.URL.Path, "team/open"), token == forgeToken:
		gitRefsAnswer(w)
	default:
		w.WriteHeader(http.StatusUnauthorized)
	}
}

// gitRefsAnswer is a Git host's answer for a repository the caller may read.
func gitRefsAnswer(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
	_, _ = io.WriteString(w, smartInfoRefsWithHead("main"))
}

// noAppToken fails the test when an App installation token was minted at any point.
func (f *gitPeople) noAppToken() {
	f.t.Helper()
	for _, c := range f.gh.Calls() {
		if strings.HasSuffix(c, "/access_tokens") {
			f.t.Errorf("an App installation token stood in for a person: %s", c)
		}
	}
}

// livePeer makes the coordinator report one live turn per thread (as a hot-reload peer would).
type livePeer struct {
	stubCloudPeer
	live map[string]string // thread id -> live turn id
}

func (p *livePeer) ActiveTurnID(threadID string) string { return p.live[threadID] }

// tokenPattern matches Git host token material (installation, OAuth, user, refresh, PAT).
var tokenPattern = regexp.MustCompile(`gh[soupr]_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{8,}|glpat-[A-Za-z0-9_-]{8,}`)

// isoTelemetrySink keeps every audit row, event and span the server writes.
type isoTelemetrySink struct {
	telemetry.NoopSink
	mu  sync.Mutex
	all []any
}

func (s *isoTelemetrySink) add(v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = append(s.all, v)
}
func (s *isoTelemetrySink) Audit(a telemetry.AuditEntry) { s.add(a) }
func (s *isoTelemetrySink) Event(e telemetry.Event)      { s.add(e) }
func (s *isoTelemetrySink) Span(sp telemetry.Span)       { s.add(sp) }

func (s *isoTelemetrySink) outcomes(action string) map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for _, x := range s.all {
		if a, ok := x.(telemetry.AuditEntry); ok && a.Action == action {
			out[a.Outcome]++
		}
	}
	return out
}

func (f *gitPeople) project(repoURL string) string {
	f.t.Helper()
	p, err := f.store.CreateProject(f.ctx, protocol.Project{WorkspaceID: f.ws, Name: "p-" + uuid.NewString()[:8], RepoURL: repoURL, CreatedByUserID: f.ada})
	if err != nil {
		f.t.Fatal(err)
	}
	return p.ID
}

type liveTurn struct{ thread, turn, token string }

// liveTurn starts a thread by createdBy with a running turn that sender sent.
func (f *gitPeople) liveTurn(projectID, createdBy, sender string, mutate func(*protocol.Thread)) liveTurn {
	f.t.Helper()
	th := protocol.Thread{WorkspaceID: f.ws, ProjectID: projectID, TargetID: f.target, Title: "t", CreatedByUserID: createdBy,
		Harness: protocol.HarnessClaudeCode, Visibility: "workspace", Branch: "feat/x"}
	if mutate != nil {
		mutate(&th)
	}
	created, err := f.store.CreateThread(f.ctx, th)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.nextTurn(created.ID, sender)
}

// nextTurn makes a turn sent by sender the thread's live one.
func (f *gitPeople) nextTurn(threadID, sender string) liveTurn {
	f.t.Helper()
	rec, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: threadID, UserID: sender, UserMessage: "go", Status: protocol.TurnStatusRunning})
	if err != nil {
		f.t.Fatal(err)
	}
	f.peer.live[threadID] = rec.ID
	tok, err := f.authSvc.IssueTurnTokenForUser(f.ctx, f.ws, sender, threadID, rec.ID, "", "", time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
	return liveTurn{thread: threadID, turn: rec.ID, token: tok}
}

func (f *gitPeople) session(userID string) string { return f.signedIn(userID, "cli") }

// signedIn is a session of the web app, the desktop app or the command line.
func (f *gitPeople) signedIn(userID, kind string) string {
	f.t.Helper()
	sess, _, _, err := f.authSvc.CreateSessionWithKind(f.ctx, f.ws, userID, "test", kind)
	if err != nil {
		f.t.Fatal(err)
	}
	return sess
}

func (f *gitPeople) call(method, path, bearer, body string) *httptest.ResponseRecorder {
	return f.callWith(method, path, map[string]string{"Authorization": "Bearer " + bearer}, body)
}

func (f *gitPeople) callWith(method, path string, headers map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr, req.Host = "127.0.0.1:41000", "127.0.0.1:8618"
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// credential asks for a git credential with a turn token and returns the answer's token ("" when
// refused), status and error code.
func (f *gitPeople) credential(bearer, repo, action string) (token string, status int, code string) {
	f.t.Helper()
	in, _ := json.Marshal(map[string]string{"repo": repo, "action": action})
	rec := f.call("POST", "/api/github/credential", bearer, string(in))
	var out struct{ Password, Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Password, rec.Code, out.Code
}

// smartInfoRefsWithHead is what a Git host answers when git reads a repository's branches.
func smartInfoRefsWithHead(headBranch string, extraRefs ...string) string {
	const sha = "0123456789abcdef0123456789abcdef01234567"
	line := func(text string) string { return fmt.Sprintf("%04x%s", len(text)+4, text) }
	out := line("# service=git-upload-pack\n") + "0000"
	if headBranch != "" {
		out += line(sha+" HEAD\x00multi_ack symref=HEAD:refs/heads/"+headBranch+" agent=git/2.40\n") + line(sha+" refs/heads/"+headBranch+"\n")
	}
	for _, ref := range extraRefs {
		out += line(sha + " " + ref + "\n")
	}
	return out + "0000"
}
