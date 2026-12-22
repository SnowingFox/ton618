package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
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
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-348 isolation guarantees for agent pushes through the workspace GitHub App, one test per
// guarantee (POST /api/github/credential and the mint path behind it). The GitHub stub records
// every request; a token it mints is a unique, real-looking ghs_ value so leaks are detectable.

// tokenPattern matches GitHub token material (installation, OAuth, user, refresh, PAT).
var tokenPattern = regexp.MustCompile(`gh[soupr]_[A-Za-z0-9_]{8,}|github_pat_[A-Za-z0-9_]{8,}`)

// isoGitHub is the GitHub API stub: it mints ghs_ tokens and records every access_tokens body.
type isoGitHub struct {
	pub    *rsa.PublicKey
	mu     sync.Mutex
	mints  []map[string]any // request bodies of POST /app/installations/{id}/access_tokens
	minted []string         // the tokens handed out
	calls  []string         // "METHOD path" of every request
}

func (g *isoGitHub) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.calls = append(g.calls, r.Method+" "+r.URL.Path)
		g.mu.Unlock()
		appJWT := func() bool {
			_, err := githubapp.VerifyAppJWT(g.pub, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
			return err == nil
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/app" && appJWT():
			// The app has more than pushing needs (workflows, administration, actions): the
			// mint must narrow it down.
			_, _ = io.WriteString(w, `{"permissions":{"contents":"write","pull_requests":"write","issues":"write","metadata":"read",
				"workflows":"write","administration":"write","actions":"write","members":"read","checks":"read","statuses":"write"}}`)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/app/installations/") && strings.HasSuffix(r.URL.Path, "/access_tokens") && appJWT():
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			tok := "ghs_" + strings.ReplaceAll(uuid.NewString(), "-", "")
			g.mu.Lock()
			g.mints = append(g.mints, body)
			g.minted = append(g.minted, tok)
			g.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"token": tok, "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/users/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 4242001, "login": strings.TrimPrefix(r.URL.Path, "/users/")})
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"message":"Not Found"}`)
		}
	})
	return mux
}

func (g *isoGitHub) mintCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.mints)
}

// isoTelemetrySink keeps every audit row, event and span the server writes (the "server logs").
type isoTelemetrySink struct {
	telemetry.NoopSink
	mu  sync.Mutex
	all []any
}

func (s *isoTelemetrySink) Audit(a telemetry.AuditEntry) {
	s.mu.Lock()
	s.all = append(s.all, a)
	s.mu.Unlock()
}
func (s *isoTelemetrySink) Event(e telemetry.Event) {
	s.mu.Lock()
	s.all = append(s.all, e)
	s.mu.Unlock()
}
func (s *isoTelemetrySink) Span(sp telemetry.Span) {
	s.mu.Lock()
	s.all = append(s.all, sp)
	s.mu.Unlock()
}

func (s *isoTelemetrySink) audits(action string) []telemetry.AuditEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []telemetry.AuditEntry
	for _, x := range s.all {
		if a, ok := x.(telemetry.AuditEntry); ok && a.Action == action {
			out = append(out, a)
		}
	}
	return out
}

// isoFixture: workspace A (alice owner, bob member) and workspace B (carol), one App
// installation on acme covering acme/api and acme/web in A, and threads with live turns.
type isoFixture struct {
	t                 *testing.T
	ctx               context.Context
	store             *db.DB
	gh                *isoGitHub
	sink              *isoTelemetrySink
	srv               *Server
	router            http.Handler
	authSvc           *auth.Service
	peer              *livePeer
	wsA, wsB          string
	alice, bob, carol string
	target            string
	localSecret       string // local mode only: the owner's local secret (a bearer the CLI may send)
	// lastCoord / lastThread: the coordinator and thread of the latest launchCapture.
	lastCoord  *turn.Coordinator
	lastThread string
}

func newIsoFixture(t *testing.T) *isoFixture { return newIsoFixtureMode(t, "jwt") }

// newIsoFixtureMode builds the fixture in an auth mode: "jwt" (multi-tenant), or "local" (one
// owner, alice in workspace A, holding the local secret the ton CLI on her computer reads).
func newIsoFixtureMode(t *testing.T, mode string) *isoFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	sfx := uuid.NewString()[:8]
	f := &isoFixture{t: t, ctx: ctx, store: store, sink: &isoTelemetrySink{}, wsA: "iso-a-" + sfx, wsB: "iso-b-" + sfx,
		alice: "iso-alice-" + sfx, bob: "iso-bob-" + sfx, carol: "iso-carol-" + sfx, target: "iso-tg-" + sfx}
	for _, ws := range []string{f.wsA, f.wsB} {
		mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, ws)
	}
	for uid, ws := range map[string]string{f.alice: f.wsA, f.bob: f.wsA, f.carol: f.wsB} {
		role := "owner"
		if uid == f.bob {
			role = "member"
		}
		mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, $1, $4)`, uid, ws, uid+"@example.com", role)
		if err := store.AddWorkspaceMember(ctx, ws, uid, role); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{f.alice, f.bob, f.carol})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{f.wsA, f.wsB})
	})
	mustExecAPI(t, store, `INSERT INTO nodes (id, workspace_id, name) VALUES ($1, $2, 'n')`, "iso-n-"+sfx, f.wsA)
	mustExecAPI(t, store, `INSERT INTO execution_targets (id, workspace_id, node_id, name, kind) VALUES ($1, $2, $3, 't', 'local')`, f.target, f.wsA, "iso-n-"+sfx)
	inst := 7<<40 + time.Now().UnixNano()%(1<<40)
	mustExecAPI(t, store, `INSERT INTO github_installations (installation_id, workspace_id, account_login, account_id, account_type, repository_selection, repositories)
		VALUES ($1, $2, 'acme', 9, 'Organization', 'selected', '["acme/api","acme/web"]')`, inst, f.wsA)

	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	f.gh = &isoGitHub{pub: &k.PublicKey}
	ghSrv := httptest.NewServer(f.gh.handler())
	t.Cleanup(ghSrv.Close)
	box, _ := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	platform := githubapp.New(githubapp.Options{DB: store, Secrets: box, APIBaseURL: ghSrv.URL, WebBaseURL: ghSrv.URL, Telemetry: f.sink,
		MultiTenant: true, App: &githubapp.StaticApp{AppID: 4343, Slug: "iso-app", ClientID: "Iv1.iso", ClientSecret: "iso-secret", PrivateKeyPEM: pemText}})
	cfg := config.Load()
	cfg.AuthMode, cfg.PublicURL, cfg.AllowedOrigins = mode, "", ""
	opts := auth.Options{}
	if mode == "local" {
		f.localSecret = "ton_ls_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		opts = auth.Options{LocalSecret: f.localSecret, LocalWorkspaceID: f.wsA, LocalUserID: f.alice}
	}
	f.authSvc = auth.NewService(store, kv.NewMemory(), cfg, opts)
	coord := turn.NewCoordinator(store, node.NewNodeHub(f.wsA, nil), harness.NewRegistry(nil), nil, nil)
	f.srv = NewServer(Dependencies{Config: cfg, DB: store, Auth: f.authSvc, KV: kv.NewMemory(), GitHub: platform, Coordinator: coord, Telemetry: f.sink})
	f.router = f.srv.Router()
	f.peer = &livePeer{live: map[string]string{}}
	coord.SetPeerProxy(f.peer)
	return f
}

// project creates a project on repoURL in ws.
func (f *isoFixture) project(ws, repoURL string) string {
	f.t.Helper()
	id := "iso-p-" + uuid.NewString()[:8]
	if _, err := f.store.CreateProject(f.ctx, protocol.Project{ID: id, WorkspaceID: ws, Name: id, RepoURL: repoURL, TargetID: f.target}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// liveThread creates a thread (createdBy, optional captain) with a running turn and returns its
// id, turn id and a turn token issued for that turn.
func (f *isoFixture) liveThread(ws, projectID, createdBy string, mutate func(*protocol.Thread)) (string, string, string) {
	f.t.Helper()
	th := protocol.Thread{WorkspaceID: ws, ProjectID: projectID, TargetID: f.target, Title: "iso", CreatedByUserID: createdBy,
		Harness: protocol.HarnessClaudeCode, Visibility: "workspace", Branch: "feat/x"}
	if mutate != nil {
		mutate(&th)
	}
	created, err := f.store.CreateThread(f.ctx, th)
	if err != nil {
		f.t.Fatal(err)
	}
	turnID := "iso-tu-" + uuid.NewString()[:8]
	mustExecAPI(f.t, f.store, `INSERT INTO turns (id, thread_id, turn_index, user_message, harness, status, started_at) VALUES ($1, $2, 1, 'go', 'claude_code', 'running', NOW())`, turnID, created.ID)
	f.peer.live[created.ID] = turnID
	tok, err := f.authSvc.IssueTurnTokenForUser(f.ctx, ws, createdBy, created.ID, turnID, "", "", time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
	return created.ID, turnID, tok
}

func (f *isoFixture) credential(tok, repo string) *httptest.ResponseRecorder {
	return f.credentialAs(map[string]string{"Authorization": "Bearer " + tok}, repo, "")
}

// credentialAs calls the endpoint with exactly these headers (no bearer = an ambient caller) and
// an optional action ("" = write).
func (f *isoFixture) credentialAs(headers map[string]string, repo, action string) *httptest.ResponseRecorder {
	in := map[string]string{"repo": repo}
	if action != "" {
		in["action"] = action
	}
	body, _ := json.Marshal(in)
	req := httptest.NewRequest(http.MethodPost, "/api/github/credential", bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:41000"
	req.Host = "127.0.0.1:8618"
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// isoHub is a real embedded local node with its own target in ws (the launch tests run a real
// turn launch on it, with HOME pointed at a temp dir).
type isoHub struct {
	hub      *node.NodeHub
	targetID string
}

func newIsoHub(t *testing.T, ws string) isoHub {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	nodeID := "iso-node-" + uuid.NewString()[:8]
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: ws, Name: "iso", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "iso-lt-" + uuid.NewString()[:8], WorkspaceID: ws, NodeID: nodeID, Name: "iso",
		Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	hub := node.NewNodeHub(ws, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, ws, "", t.TempDir()))
	return isoHub{hub: hub, targetID: tgt.ID}
}
