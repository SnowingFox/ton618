package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type syncNodeRuntime struct {
	id      string
	tgt     target.ExecutionTarget
	ep      *cloudsync.Endpoint
	sandbox bool
}

func (n *syncNodeRuntime) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: n.id, Status: protocol.NodeStatusOnline, Capabilities: []string{node.CapabilityCloudSync, node.CapabilityGitReturn}}
}
func (n *syncNodeRuntime) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.tgt, nil
}
func (n *syncNodeRuntime) ReadFile(context.Context, string) ([]byte, error) { return nil, nil }
func (n *syncNodeRuntime) HTTPGetLocal(context.Context, string) ([]byte, int, error) {
	return nil, 0, nil
}
func (n *syncNodeRuntime) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return &node.ProxyHTTPResponse{StatusCode: 200}, nil
}
func (n *syncNodeRuntime) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, nil
}
func (n *syncNodeRuntime) CloudSync(ctx context.Context, req cloudsync.Request) (cloudsync.Response, error) {
	return n.ep.Handle(ctx, req, n.sandbox)
}

type multiNodeResolver struct {
	mu      sync.RWMutex
	nodes   map[string]node.NodeRuntime
	sandbox node.NodeRuntime
}

func (r *multiNodeResolver) GetNode(id string) (node.NodeRuntime, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if strings.HasPrefix(id, "sandbox-") && r.sandbox != nil {
		return r.sandbox, true
	}
	rt, ok := r.nodes[id]
	return rt, ok
}
func (r *multiNodeResolver) DefaultNode() (node.NodeRuntime, bool) { return nil, false }
func (r *multiNodeResolver) setOnline(id string, rt node.NodeRuntime) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rt == nil {
		delete(r.nodes, id)
	} else {
		r.nodes[id] = rt
	}
}

type cloudSyncEnv struct {
	pg       *db.DB
	wsID     string
	blobs    *blobstore.LocalFS
	svc      *sandbox.Service
	drv      *fake.Driver
	coord    *turn.Coordinator
	bc       *captureBroadcaster
	resolver *multiNodeResolver
	sbHome   string
	devTgt   protocol.ExecutionTarget
	cloudTgt protocol.ExecutionTarget
	mu       sync.Mutex
	reqs     []harness.TurnRequest
	onTurn   func(req harness.TurnRequest)
}

// foldersInTheCloud is the rule from before TON-534, when a folder could go to the cloud. Threads that were started then go on
// (Coordinator.PlaceProblem), so what they do there is still tested.
func (e *cloudSyncEnv) foldersInTheCloud(allowed bool) {
	e.pg.SetOnProvider(func(repoURL string) bool { return allowed || repoURL != "" })
}

func newCloudSyncEnv(t *testing.T) *cloudSyncEnv {
	t.Helper()
	pg, wsID := cloudFixture(t)
	ctx := context.Background()

	blobs, err := blobstore.NewLocalFS(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	sbHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	devHome, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Register cloud service (recorded fake driver).
	svcID := fmt.Sprintf("svc_sync_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: 50 * time.Millisecond})
	t.Cleanup(drv.Close)
	if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: pg, Config: cfg, Scope: "sync-turn-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("other service")
				}
				return drv, nil
			},
		},
		Tokens: cloudTokens{}, Nodes: cloudNodesUp{},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// Targets in Postgres: device target ("Studio Mac") and workspace cloud target.
	devNodeID := "dev-mac-" + wsID[:8]
	if _, err := pg.UpsertNode(ctx, protocol.NodeInfo{
		ID: devNodeID, WorkspaceID: wsID, Name: "Studio Mac", Kind: "device", Access: "shared", Status: protocol.NodeStatusOnline,
	}); err != nil {
		t.Fatal(err)
	}
	devTgt, err := pg.CreateTarget(ctx, protocol.ExecutionTarget{
		ID: "tgt-dev-" + wsID[:8], WorkspaceID: wsID, NodeID: devNodeID, Name: "Studio Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
	})
	if err != nil {
		t.Fatal(err)
	}
	cloudTgt, err := pg.EnsureCloudTarget(ctx, wsID)
	if err != nil {
		t.Fatal(err)
	}

	devRT := &syncNodeRuntime{id: devNodeID, tgt: &machineShellTarget{home: devHome}, ep: &cloudsync.Endpoint{}, sandbox: false}
	sbRT := &syncNodeRuntime{id: "sandbox-any", tgt: &machineShellTarget{home: sbHome}, ep: &cloudsync.Endpoint{}, sandbox: true}
	resolver := &multiNodeResolver{
		nodes:   map[string]node.NodeRuntime{devNodeID: devRT},
		sandbox: sbRT,
	}

	env := &cloudSyncEnv{
		pg: pg, wsID: wsID, blobs: blobs, svc: svc, drv: drv, resolver: resolver,
		sbHome: sbHome, devTgt: devTgt, cloudTgt: cloudTgt, bc: &captureBroadcaster{},
	}

	reg := harness.NewRegistry(nil)
	reg.Register(&fakeRunner{
		id: protocol.HarnessClaudeCode,
		run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			env.mu.Lock()
			env.reqs = append(env.reqs, req)
			fn := env.onTurn
			env.mu.Unlock()
			if fn != nil {
				fn(req)
			}
			return &harness.TurnOutcome{FinalText: "done"}, nil
		},
	})

	coord := turn.NewCoordinator(pg, resolver, reg, env.bc, nil)
	coord.SetBlobStore(blobs)
	coord.SetCloud(svc, nil)
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo { return cloudBYOK })
	coord.SetTurnTokenIssuer(&senderIssuer{})
	env.coord = coord
	return env
}

func (e *cloudSyncEnv) lastCheckout(threadID string) *protocol.ThreadCheckoutStatus {
	e.bc.mu.Lock()
	defer e.bc.mu.Unlock()
	var out *protocol.ThreadCheckoutStatus
	for _, ev := range e.bc.wsEv {
		if ev.Type == "thread.checkout" && ev.ThreadID == threadID && ev.Checkout != nil {
			out = ev.Checkout
		}
	}
	return out
}

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func readFileStr(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCloudSyncFolderUploadBaselineRebuildAndConflictApply(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	e.foldersInTheCloud(true)

	// Non-git local folder with normal files, gitignore, node_modules, and 2 secret files.
	localDir := filepath.Join(t.TempDir(), "my-notes")
	writeFile(t, localDir, "README.md", "original readme\n")
	writeFile(t, localDir, "keep.txt", "unchanged\n")
	writeFile(t, localDir, "old.txt", "remove me\n")
	writeFile(t, localDir, ".gitignore", "*.log\n")
	writeFile(t, localDir, "debug.log", "ignored\n")
	writeFile(t, localDir, "node_modules/pkg/index.js", "ignored\n")
	writeFile(t, localDir, ".env", "SECRET=1\n")
	writeFile(t, localDir, ".aws/credentials", "aws_secret=2\n")

	proj, err := e.pg.CreateProject(ctx, protocol.Project{
		WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "my-notes", Cwd: localDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	th, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		Title: "Folder sync", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Record explicit user-initiated handoff intent.
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID:                th.ID,
		WorkspaceID:             e.wsID,
		ProjectID:               proj.ID,
		Mode:                    "folder",
		HandoffPending:          true,
		HandoffSourceTargetID:   e.devTgt.ID,
		HandoffSourceDeviceName: e.devTgt.Name,
		HandoffSourcePath:       localDir,
		FolderName:              "my-notes",
	}); err != nil {
		t.Fatal(err)
	}

	// Turn 1: agent edits README.md, adds cloud_new.txt, removes old.txt.
	e.onTurn = func(req harness.TurnRequest) {
		writeFile(t, req.Cwd, "README.md", "edited in cloud turn 1\n")
		writeFile(t, req.Cwd, "cloud_new.txt", "created in cloud\n")
		_ = os.Remove(filepath.Join(req.Cwd, "old.txt"))
	}
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "update notes"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}

	if len(e.reqs) != 1 {
		t.Fatalf("expected 1 turn, got %d", len(e.reqs))
	}
	req1 := e.reqs[0]
	if !strings.HasSuffix(req1.Cwd, "/my-notes") {
		t.Fatalf("cwd = %q, want .../my-notes", req1.Cwd)
	}
	if strings.Contains(req1.SystemInstructions, "has no git remote; its code is only on") {
		t.Fatalf("agent brief should not say code missing when copy is present:\n%s", req1.SystemInstructions)
	}
	if !strings.Contains(req1.SystemInstructions, "local folder copy") {
		t.Fatalf("agent brief missing folder copy note:\n%s", req1.SystemInstructions)
	}
	// Secret files never entered the sandbox; baseline git commit exists in sandbox only.
	if _, err := os.Stat(filepath.Join(req1.Cwd, ".env")); !os.IsNotExist(err) {
		t.Fatal(".env reached sandbox")
	}
	if _, err := os.Stat(filepath.Join(localDir, ".git")); !os.IsNotExist(err) {
		t.Fatal("device folder must never have .git initialized")
	}
	if logMsg := runGit(t, req1.Cwd, "log", "-1", "--format=%s"); logMsg != "Cloud folder baseline" {
		t.Fatalf("sandbox baseline commit = %q", logMsg)
	}

	st := e.lastCheckout(th.ID)
	if st == nil || st.Sandbox == nil || st.Sandbox.NoCode {
		t.Fatalf("expected code present in checkout status: %+v", st)
	}
	var folderStep *protocol.CheckoutStep
	for i := range st.Steps {
		if st.Steps[i].ID == protocol.CheckoutStepFolderSync {
			folderStep = &st.Steps[i]
		}
	}
	if folderStep == nil || folderStep.Status != protocol.CheckoutStepCompleted ||
		!strings.Contains(folderStep.Detail, "from Studio Mac") ||
		!strings.Contains(folderStep.Detail, "2 secret files skipped") {
		t.Fatalf("folder step = %+v", folderStep)
	}

	// Verify change set was captured on end-of-turn.
	ts, err := e.pg.GetCloudThreadSync(ctx, th.ID)
	if err != nil || ts.ChangesetBlobKey == "" || ts.ChangesetSummary.Files != 3 {
		t.Fatalf("expected 3 changed files captured: %+v err=%v", ts, err)
	}

	// Kill sandbox 1 -> fresh sandbox 2 starts on Turn 2 and rebuilds from base + changeset!
	live, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing proves that the copy on the server is everything, so the first End says so and keeps the sandbox.
	end := func() (db.CloudSandboxRow, error) {
		return e.svc.Kill(ctx, live.ID, seenNow(t, e.pg, live.ID), sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest)
	}
	var kept *sandbox.KeptError
	if r, err := end(); !errors.As(err, &kept) || r.State != protocol.CloudSandboxPaused || r.SaveOutcome != db.CloudSaveUnproven {
		t.Fatalf("the first End = %s, %q, %v, want it kept", r.State, r.SaveOutcome, err)
	}
	if _, err := end(); err != nil {
		t.Fatal(err)
	}
	// Fresh sandbox filesystem (new home dir).
	sbHome2, _ := filepath.EvalSymlinks(t.TempDir())
	e.resolver.sandbox = &syncNodeRuntime{id: "sandbox-any", tgt: &machineShellTarget{home: sbHome2}, ep: &cloudsync.Endpoint{}, sandbox: true}

	var seenInTurn2 string
	e.onTurn = func(req harness.TurnRequest) {
		seenInTurn2 = readFileStr(t, req.Cwd, "cloud_new.txt")
		writeFile(t, req.Cwd, "README.md", "edited in cloud turn 2\n")
	}
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "turn 2"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if seenInTurn2 != "created in cloud\n" {
		t.Fatalf("sandbox 2 did not restore turn 1 changeset: got %q", seenInTurn2)
	}

	// User edits README.md locally -> Continue on device applies changeset with conflict!
	writeFile(t, localDir, "README.md", "local conflicting edit\n")
	res, applied, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", e.devTgt.ID, localDir)
	if err != nil || !applied || res == nil {
		t.Fatalf("ApplyCloudChangesToDevice: applied=%v res=%+v err=%v", applied, res, err)
	}
	if res.Files != 2 || strings.Join(res.Conflicts, ",") != "README.md.cloud" {
		t.Fatalf("unexpected apply result: %+v", res)
	}
	if readFileStr(t, localDir, "README.md") != "local conflicting edit\n" ||
		readFileStr(t, localDir, "README.md.cloud") != "edited in cloud turn 2\n" ||
		readFileStr(t, localDir, "cloud_new.txt") != "created in cloud\n" {
		t.Fatal("device folder state mismatch after apply")
	}
	if _, err := os.Stat(filepath.Join(localDir, "old.txt")); !os.IsNotExist(err) {
		t.Fatal("old.txt should have been deleted on device")
	}
	applySt := e.lastCheckout(th.ID)
	if applySt == nil || len(applySt.Steps) != 1 || applySt.Steps[0].Label != "Cloud changes applied" ||
		applySt.Steps[0].Detail != "2 files · 1 conflict (README.md.cloud)" {
		t.Fatalf("apply checkout status = %+v", applySt)
	}
}

func TestCloudSyncFolderOverCapAndOfflineFallback(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	e.foldersInTheCloud(true)

	// 1. Over-cap test: set tiny byte cap, verify nothing uploads and Setup line explains why.
	t.Setenv("TON618_CLOUD_FOLDER_MAX_BYTES", "20")
	bigDir := filepath.Join(t.TempDir(), "too-big")
	writeFile(t, bigDir, "data.txt", strings.Repeat("a", 64))

	projBig, err := e.pg.CreateProject(ctx, protocol.Project{
		WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "too-big", Cwd: bigDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	thBig, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: projBig.ID, TargetID: e.cloudTgt.ID,
		Title: "Big folder", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID: thBig.ID, WorkspaceID: e.wsID, ProjectID: projBig.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name,
		HandoffSourcePath: bigDir, FolderName: "too-big",
	})
	if _, err := e.coord.StartTurn(ctx, thBig.ID, turn.StartTurnInput{Message: "check"}); err != nil {
		t.Fatal(err)
	}
	_ = e.coord.WaitThreadIdle(ctx, thBig.ID)

	if keys, _ := e.blobs.List(ctx, "cloud-sync"); len(keys) != 0 {
		t.Fatalf("over-cap folder must upload nothing, found blobs: %v", keys)
	}
	stBig := e.lastCheckout(thBig.ID)
	if stBig == nil || stBig.Phase != protocol.CheckoutPhaseError || stBig.Without != protocol.CheckoutWithoutCode || !strings.Contains(stBig.Error, ".gitignore") {
		t.Fatalf("over-cap checkout status = %+v", stBig)
	}

	// 2. Offline device with a server-retained copy (uploaded 2h ago): sandbox uses it and shows age!
	t.Setenv("TON618_CLOUD_FOLDER_MAX_BYTES", "10485760")
	okDir := filepath.Join(t.TempDir(), "offline-proj")
	writeFile(t, okDir, "hello.txt", "cached hello\n")
	projOff, err := e.pg.CreateProject(ctx, protocol.Project{
		WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "offline-proj", Cwd: okDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Seed a cached copy by pulling once while online, then taking the device offline.
	uploader := &cloudsync.Uploader{Blobs: e.blobs, Store: e.pg}
	devRT, _ := e.resolver.GetNode(e.devTgt.NodeID)
	pull, err := cloudsync.PullFromNode(ctx, devRT.(node.CloudSyncRuntime).CloudSync, uploader, cloudsync.PullRequest{
		WorkspaceID: e.wsID, ProjectID: projOff.ID, FolderKey: "primary",
		NodeReq: cloudsync.Request{Kind: cloudsync.Folder, Dir: okDir, Limits: cloudsync.Policy()},
	})
	if err != nil {
		t.Fatal(err)
	}
	twoHoursAgo := time.Now().UTC().Add(-2 * time.Hour)
	if _, _, err := e.pg.UpsertCloudFolderCopy(ctx, db.CloudFolderCopyRow{
		WorkspaceID: e.wsID, ProjectID: projOff.ID, FolderKey: "primary", FolderName: "offline-proj",
		SourceTargetID: e.devTgt.ID, SourceDeviceName: e.devTgt.Name, SourcePath: okDir,
		ManifestHash: pull.Summary.ManifestHash, BlobKey: pull.BlobKey, ArchiveSHA256: pull.ArchiveSHA256,
		ArchiveBytes: pull.ArchiveBytes, Summary: pull.Summary,
		CreatedAt: twoHoursAgo, LastUsedAt: twoHoursAgo, ExpiresAt: time.Now().UTC().Add(7 * 24 * time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	// Take the device offline!
	e.resolver.setOnline(e.devTgt.NodeID, nil)

	thOff, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: projOff.ID, TargetID: e.cloudTgt.ID,
		Title: "Offline copy", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID: thOff.ID, WorkspaceID: e.wsID, ProjectID: projOff.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name,
		HandoffSourcePath: okDir, FolderName: "offline-proj",
	})
	var seenOffline string
	e.onTurn = func(req harness.TurnRequest) {
		seenOffline = readFileStr(t, req.Cwd, "hello.txt")
	}
	if _, err := e.coord.StartTurn(ctx, thOff.ID, turn.StartTurnInput{Message: "read cached"}); err != nil {
		t.Fatal(err)
	}
	_ = e.coord.WaitThreadIdle(ctx, thOff.ID)

	if seenOffline != "cached hello\n" {
		t.Fatalf("offline cached file = %q, want cached hello", seenOffline)
	}
	stOff := e.lastCheckout(thOff.ID)
	var stepOff *protocol.CheckoutStep
	for i := range stOff.Steps {
		if stOff.Steps[i].ID == protocol.CheckoutStepFolderSync {
			stepOff = &stOff.Steps[i]
		}
	}
	if stepOff == nil || stepOff.Status != protocol.CheckoutStepCompleted ||
		!strings.Contains(stepOff.Detail, "Folder copy from 2h ago (device offline)") {
		t.Fatalf("offline step = %+v", stepOff)
	}
}

func TestCloudSyncGitBundleOverlayThroughCoordinator(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)

	// Bare remote + device checkout with unpushed commit, staged, unstaged, untracked, secret, and >2MB untracked.
	remote := bareRemote(t)
	devRepo := filepath.Join(t.TempDir(), "dev-repo")
	runGit(t, filepath.Dir(devRepo), "clone", "-q", remote, devRepo)
	remoteHeadBefore := runGit(t, remote, "rev-parse", "refs/heads/main")

	writeFile(t, devRepo, "committed.txt", "unpushed commit\n")
	runGit(t, devRepo, "add", "committed.txt")
	runGit(t, devRepo, "commit", "-qm", "local unpushed")
	deviceHead := runGit(t, devRepo, "rev-parse", "HEAD")

	writeFile(t, devRepo, "staged.txt", "staged content\n")
	runGit(t, devRepo, "add", "staged.txt")
	writeFile(t, devRepo, "committed.txt", "unstaged modification\n")
	writeFile(t, devRepo, "untracked.txt", "fresh file\n")
	writeFile(t, devRepo, ".env", "SECRET=nope\n")
	writeFile(t, devRepo, "huge.bin", strings.Repeat("z", cloudsync.DefaultGitUntrackedMaxBytes+10))

	proj, err := e.pg.CreateProject(ctx, protocol.Project{
		WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "demo-repo", Cwd: devRepo,
		RepoURL: remote, DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	th, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		Branch: "ton618/carry-test", Title: "Carry git", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "git_overlay",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name,
		HandoffSourcePath: devRepo, HandoffSourceBranch: "main",
	}); err != nil {
		t.Fatal(err)
	}

	var sbHead, sbStatus, sbUntracked string
	e.onTurn = func(req harness.TurnRequest) {
		sbHead = runGit(t, req.Cwd, "rev-parse", "HEAD")
		sbStatus = runGit(t, req.Cwd, "status", "--porcelain")
		sbUntracked = readFileStr(t, req.Cwd, "untracked.txt")
		if _, err := os.Stat(filepath.Join(req.Cwd, ".env")); !os.IsNotExist(err) {
			t.Errorf(".env leaked into sandbox git worktree")
		}
		if _, err := os.Stat(filepath.Join(req.Cwd, "huge.bin")); !os.IsNotExist(err) {
			t.Errorf(">2MB untracked huge.bin leaked into sandbox git worktree")
		}
	}
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "continue work"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}

	if sbHead != deviceHead {
		t.Fatalf("sandbox HEAD %s != device HEAD %s", sbHead, deviceHead)
	}
	if sbUntracked != "fresh file\n" || !strings.Contains(sbStatus, "A  staged.txt") || !strings.Contains(sbStatus, "M committed.txt") {
		t.Fatalf("unexpected sandbox git status:\n%s", sbStatus)
	}
	// Never pushed any temp branch or unpushed commit to the user's remote!
	if runGit(t, remote, "rev-parse", "refs/heads/main") != remoteHeadBefore {
		t.Fatal("user remote main was modified")
	}
	if refs := runGit(t, remote, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/main" {
		t.Fatalf("unexpected temp branches pushed to user remote: %q", refs)
	}

	st := e.lastCheckout(th.ID)
	var lcStep *protocol.CheckoutStep
	for i := range st.Steps {
		if st.Steps[i].ID == protocol.CheckoutStepLocalChanges {
			lcStep = &st.Steps[i]
		}
	}
	if lcStep == nil || lcStep.Status != protocol.CheckoutStepCompleted ||
		!strings.Contains(lcStep.Detail, "1 commit") ||
		!strings.Contains(lcStep.Detail, "3 files from Studio Mac") ||
		!strings.Contains(lcStep.Detail, "1 secret file skipped") ||
		!strings.Contains(lcStep.Detail, "1 large file skipped") {
		t.Fatalf("local_changes step = %+v", lcStep)
	}
	// End-of-turn capture stored a self-contained downloadable patch (no prerequisite fetch needed!).
	ts, err := e.pg.GetCloudThreadSync(ctx, th.ID)
	if err != nil || ts.ChangesetBlobKey == "" {
		t.Fatalf("expected git_overlay downloadable patch captured: %+v err=%v", ts, err)
	}
	rc, err := e.blobs.Get(ctx, ts.ChangesetBlobKey)
	if err != nil {
		t.Fatal(err)
	}
	var pbuf strings.Builder
	buf := make([]byte, 4096)
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			pbuf.Write(buf[:n])
		}
		if rerr != nil {
			break
		}
	}
	_ = rc.Close()
	if !strings.Contains(pbuf.String(), "unstaged modification") || !strings.Contains(pbuf.String(), "staged content") || !strings.Contains(pbuf.String(), "fresh file") {
		t.Fatalf("captured git patch missing expected changes:\n%s", pbuf.String())
	}
}

// TON-213 x TON-217 bug #1: a side thread cold-starting a git-imported main thread's shared sandbox
// must restore the owner's carried git bundle from the server blob store (never lose carried work or
// let main's next reused turn overwrite the server blob without the carried commits). Also verifies
// that reused sandboxes check the overlay marker instead of blindly trusting reused=true.
func TestCloudSyncSideColdStartPreservesCarriedGitOverlay(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)

	remote := bareRemote(t)
	devRepo := filepath.Join(t.TempDir(), "dev-repo-side")
	runGit(t, filepath.Dir(devRepo), "clone", "-q", remote, devRepo)

	writeFile(t, devRepo, "carried.txt", "unpushed carried commit\n")
	runGit(t, devRepo, "add", "carried.txt")
	runGit(t, devRepo, "commit", "-qm", "carried local commit")
	deviceHead := runGit(t, devRepo, "rev-parse", "HEAD")
	writeFile(t, devRepo, "untracked_note.txt", "carried untracked\n")

	proj, err := e.pg.CreateProject(ctx, protocol.Project{
		WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "demo-repo-side", Cwd: devRepo,
		RepoURL: remote, DefaultBranch: "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	mainTh, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		Branch: "ton618/carry-side", Title: "Carry git main", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	sideTh, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		ParentThreadID: mainTh.ID, Branch: mainTh.Branch,
		Title: "Side chat", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID: mainTh.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "git_overlay",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name,
		HandoffSourcePath: devRepo, HandoffSourceBranch: "main",
	}); err != nil {
		t.Fatal(err)
	}

	// Main turn 1 imports the local git bundle and captures it to server blobs.
	if _, err := e.coord.StartTurn(ctx, mainTh.ID, turn.StartTurnInput{Message: "main turn 1"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, mainTh.ID); err != nil {
		t.Fatal(err)
	}

	// Idle-kill sandbox 1 and spin up a completely fresh sandbox filesystem (device goes offline too).
	live1, err := e.pg.GetLiveThreadSandbox(ctx, mainTh.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Kill(ctx, live1.ID, seenNow(t, e.pg, live1.ID), sandbox.Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle); err != nil {
		t.Fatal(err)
	}
	// Destroy sandbox 1's filesystem so sandbox 2 is genuinely a fresh empty container.
	_ = os.RemoveAll(e.sbHome)
	e.resolver.setOnline(e.devTgt.NodeID, nil)
	sbHome2, _ := filepath.EvalSymlinks(t.TempDir())
	e.resolver.sandbox = &syncNodeRuntime{id: "sandbox-2", tgt: &machineShellTarget{home: sbHome2}, ep: &cloudsync.Endpoint{}, sandbox: true}

	// Side thread cold-starts the shared sandbox: must restore main's carried commit + untracked file.
	var sideHead, sideUntracked string
	e.onTurn = func(req harness.TurnRequest) {
		sideHead = runGit(t, req.Cwd, "rev-parse", "HEAD")
		if b, rerr := os.ReadFile(filepath.Join(req.Cwd, "untracked_note.txt")); rerr == nil {
			sideUntracked = string(b)
		}
	}
	if _, err := e.coord.StartTurn(ctx, sideTh.ID, turn.StartTurnInput{Message: "side inspect"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, sideTh.ID); err != nil {
		t.Fatal(err)
	}
	if sideHead != deviceHead {
		turns, _ := e.pg.ListTurns(ctx, sideTh.ID)
		t.Fatalf("side cold start HEAD = %s, want carried %s (turns=%+v)", sideHead, deviceHead, turns)
	}
	if sideUntracked != "carried untracked\n" {
		t.Fatalf("side cold start untracked_note.txt = %q, want carried untracked", sideUntracked)
	}

	// Main turn 2 reuses sandbox 2 and still sees the carried commit + untracked file.
	var mainHead2, mainUntracked2 string
	e.onTurn = func(req harness.TurnRequest) {
		mainHead2 = runGit(t, req.Cwd, "rev-parse", "HEAD")
		if b, rerr := os.ReadFile(filepath.Join(req.Cwd, "untracked_note.txt")); rerr == nil {
			mainUntracked2 = string(b)
		}
	}
	if _, err := e.coord.StartTurn(ctx, mainTh.ID, turn.StartTurnInput{Message: "main turn 2"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, mainTh.ID); err != nil {
		t.Fatal(err)
	}
	if mainHead2 != deviceHead || mainUntracked2 != "carried untracked\n" {
		t.Fatalf("main turn 2 lost carried work: HEAD=%s untracked=%q", mainHead2, mainUntracked2)
	}

	// Also verify marker check on reused sandbox: reset checkout to remote base and delete
	// cloud-overlay.json -> main turn 3 must NOT blindly skip and must restore from server blob.
	latestMain, err := e.pg.GetThread(ctx, mainTh.ID)
	if err != nil {
		t.Fatal(err)
	}
	wt := latestMain.WorktreePath
	if wt == "" {
		wt = latestMain.Cwd
	}
	gitDir := runGit(t, wt, "rev-parse", "--git-dir")
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(wt, gitDir)
	}
	_ = os.Remove(filepath.Join(gitDir, "cloud-overlay.json"))
	runGit(t, wt, "reset", "--hard", "origin/main")
	runGit(t, wt, "clean", "-fd")

	var mainHead3, mainUntracked3 string
	e.onTurn = func(req harness.TurnRequest) {
		mainHead3 = runGit(t, req.Cwd, "rev-parse", "HEAD")
		if b, rerr := os.ReadFile(filepath.Join(req.Cwd, "untracked_note.txt")); rerr == nil {
			mainUntracked3 = string(b)
		}
	}
	if _, err := e.coord.StartTurn(ctx, mainTh.ID, turn.StartTurnInput{Message: "main turn 3 after marker removed"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, mainTh.ID); err != nil {
		t.Fatal(err)
	}
	if mainHead3 != deviceHead || mainUntracked3 != "carried untracked\n" {
		t.Fatalf("reused sandbox without marker skipped restore: HEAD=%s untracked=%q", mainHead3, mainUntracked3)
	}
}

// TON-213 x TON-217 bugs #1 (folder) & #2: side threads on a folder-mode main thread must
// (a) when attaching to the running main sandbox, run in /workspace/<folder> with the folder brief
// and NEVER receive the "code is only on <device>... Don't guess" no-code note; and
// (b) when cold-starting the shared sandbox after a kill, unpack the owner's folder from server blobs.
func TestCloudSyncSideThreadOnFolderMainSeesFolderAndBrief(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	e.foldersInTheCloud(true)

	localDir := filepath.Join(t.TempDir(), "local-folder")
	writeFile(t, localDir, "README.md", "folder readme\n")
	writeFile(t, localDir, "src/app.txt", "hello folder\n")

	proj, err := e.pg.CreateProject(ctx, protocol.Project{
		WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "local-folder", Cwd: localDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	mainTh, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		Title: "Folder main", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	sideTh, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID,
		ParentThreadID: mainTh.ID,
		Title:          "Folder side", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID: mainTh.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name,
		HandoffSourcePath: localDir, FolderName: "local-folder",
	}); err != nil {
		t.Fatal(err)
	}

	// Main turn 1 unpacks the folder into the sandbox.
	if _, err := e.coord.StartTurn(ctx, mainTh.ID, turn.StartTurnInput{Message: "main turn 1"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, mainTh.ID); err != nil {
		t.Fatal(err)
	}

	// (a) Side turn attaches to running main sandbox: sees README.md, gets folder brief, NO "code is only on" note.
	var attachReq harness.TurnRequest
	var attachReadme string
	e.onTurn = func(req harness.TurnRequest) {
		attachReq = req
		if b, rerr := os.ReadFile(filepath.Join(req.Cwd, "README.md")); rerr == nil {
			attachReadme = string(b)
		}
	}
	if _, err := e.coord.StartTurn(ctx, sideTh.ID, turn.StartTurnInput{Message: "side attach"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, sideTh.ID); err != nil {
		t.Fatal(err)
	}
	if attachReadme != "folder readme\n" {
		t.Fatalf("side attach README.md = %q, want folder readme", attachReadme)
	}
	if strings.Contains(attachReq.SystemInstructions, "its code is only on") || strings.Contains(attachReq.SystemInstructions, "Don't guess") {
		t.Fatalf("side attach on folder-mode main falsely told code is missing:\n%s", attachReq.SystemInstructions)
	}
	if !strings.Contains(attachReq.SystemInstructions, "contains a copy of") {
		t.Fatalf("side attach on folder-mode main missing folder brief:\n%s", attachReq.SystemInstructions)
	}

	// (b) Kill sandbox -> side thread cold-starts sandbox 2 (device offline): must unpack owner's folder!
	live, err := e.pg.GetLiveThreadSandbox(ctx, mainTh.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Kill(ctx, live.ID, seenNow(t, e.pg, live.ID), sandbox.Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(e.sbHome)
	e.resolver.setOnline(e.devTgt.NodeID, nil)
	sbHome2, _ := filepath.EvalSymlinks(t.TempDir())
	e.resolver.sandbox = &syncNodeRuntime{id: "sandbox-2", tgt: &machineShellTarget{home: sbHome2}, ep: &cloudsync.Endpoint{}, sandbox: true}

	var coldReq harness.TurnRequest
	var coldApp string
	e.onTurn = func(req harness.TurnRequest) {
		coldReq = req
		if b, rerr := os.ReadFile(filepath.Join(req.Cwd, "src/app.txt")); rerr == nil {
			coldApp = string(b)
		}
	}
	if _, err := e.coord.StartTurn(ctx, sideTh.ID, turn.StartTurnInput{Message: "side cold start"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, sideTh.ID); err != nil {
		t.Fatal(err)
	}
	if coldApp != "hello folder\n" {
		t.Fatalf("side cold start src/app.txt = %q, want hello folder", coldApp)
	}
	if strings.Contains(coldReq.SystemInstructions, "its code is only on") || strings.Contains(coldReq.SystemInstructions, "Don't guess") {
		t.Fatalf("side cold start on folder-mode main falsely told code is missing:\n%s", coldReq.SystemInstructions)
	}
	if !strings.Contains(coldReq.SystemInstructions, "contains a copy of") {
		t.Fatalf("side cold start on folder-mode main missing folder brief:\n%s", coldReq.SystemInstructions)
	}
}
