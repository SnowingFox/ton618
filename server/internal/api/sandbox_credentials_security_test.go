package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

type hubSandboxNodes struct{ hub *node.NodeHub }

func (n hubSandboxNodes) Connected(id string) bool {
	if n.hub == nil {
		return false
	}
	_, ok := n.hub.GetNode(id)
	return ok
}

func (n hubSandboxNodes) Disconnect(id string) {
	if n.hub != nil {
		n.hub.Disconnect(id)
	}
}

func (n hubSandboxNodes) Drop(id, reason string) {
	if n.hub != nil {
		n.hub.Drop(id, reason)
	}
}

// TestSandboxCredentialSecurityMatrix verifies every TON-257 attack vector end-to-end:
//   - prebuild sandboxes (Kind="prebuild", ThreadID="") cannot mint GitHub/GitLab credentials or
//     git identity (even when forging another thread's ID);
//   - killed, failed, killing, paused, pausing, creating, and missing sandboxes cannot mint;
//   - cross-repo requests (unrelated workspace repo, path traversal, no-project thread, folder-only
//     project, GitLab project asking for github.com) are denied;
//   - foreign req.ThreadID (unrelated thread or another parent's side thread) is denied;
//   - unset TON618_THREAD_ID still binds {Type: "thread", ID: sb.ThreadID} from DB so explicit
//     thread-level read-only grants are enforced by the real grants.CredentialBroker;
//   - active side-thread lease (HoldSideChecked) refuses write credentials on BOTH GitHub and
//     GitLab even when TON618_THREAD_ID is unset OR forged to the parent thread's ID, and recovers
//     cleanly once the side-thread lease releases;
//   - Kill() immediately disconnects a live /ws/nodes sandbox DaemonClient and revokes its token.
func TestSandboxCredentialSecurityMatrix(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	gh := f.connectGitHub(t, f.creator.ID, "creator-gh")
	gh.SetRepo(githubstub.Repo{FullName: "acme/widgets", Private: true, Access: map[string]githubstub.Perm{"creator-gh": githubstub.Write}})
	gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})

	svcID := fmt.Sprintf("svc_cred_sec_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: 20 * time.Millisecond, MemoryPause: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})

	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	hub := f.srv.nodeHub
	svc := sandbox.New(sandbox.Options{
		Store:  f.store,
		Config: cfg,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("unrelated test service")
				}
				return drv, nil
			},
		},
		Tokens:        f.authn,
		Nodes:         hubSandboxNodes{hub: hub},
		Scope:         "cred-sec-test",
		ServerWSURL:   "ws://test/ws/nodes",
		ServerBaseURL: "https://cloud.example",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	svc.SetWorkSaver(provenSaver{}) // Kill ends a used sandbox at once only when its work is saved
	f.srv.SetCloud(svc)

	// Projects: GitHub primary, unrelated GitHub repo, folder-only (no repo), and GitLab repo.
	ghProj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "Widgets", TargetID: "tgt-" + f.teamWS.ID,
		Cwd: "/srv/widgets", RepoURL: "https://github.com/acme/widgets.git", DefaultBranch: "main",
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	folderProj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "FolderOnly", TargetID: "tgt-" + f.teamWS.ID,
		Cwd: "/srv/folder", CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	glProj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "GitLabSvc", TargetID: "tgt-" + f.teamWS.ID,
		Cwd: "/srv/gl", RepoURL: "https://gitlab.example.org/team/service.git", DefaultBranch: "main",
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := f.store.EnsureCloudTarget(ctx, f.teamWS.ID); err != nil {
		t.Fatal(err)
	}
	makeCloudThread := func(title, projectID string) protocol.Thread {
		th, err := f.store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: f.teamWS.ID, ProjectID: projectID, TargetID: db.CloudTargetID(f.teamWS.ID),
			CreatedByUserID: f.creator.ID, Visibility: "workspace", Title: title,
			Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
		})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}

	mainThread := makeCloudThread("main-gh", ghProj.ID)
	otherThread := makeCloudThread("other-gh", ghProj.ID)
	noProjThread := makeCloudThread("no-proj", "")
	folderThread := makeCloudThread("folder-only", folderProj.ID)
	glThread := makeCloudThread("main-gl", glProj.ID)

	sideThread, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, ProjectID: ghProj.ID, TargetID: db.CloudTargetID(f.teamWS.ID),
		ParentThreadID: mainThread.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "side-gh", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherSideThread, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, ProjectID: ghProj.ID, TargetID: db.CloudTargetID(f.teamWS.ID),
		ParentThreadID: otherThread.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "other-side-gh", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Wire a REAL grants.CredentialBroker backed by DB + GitHubConnector
	// (with GitHubConnector.ImplicitGrant() giving workspace repo:* [read, write]!) so this test
	// proves the exact workspace-wildcard escalation from TON-257 is impossible.
	gstore := grants.NewStore(f.store, grants.StoreOptions{})
	ghConn := grants.NewGitHubConnector(grants.NoHostGitHubResolver)
	gstore.RegisterConnector(ghConn)
	if _, err := gstore.UpsertAccount(ctx, grants.Account{
		WorkspaceID: f.teamWS.ID, Connector: grants.ConnectorGitHub,
		AccountLabel: "app:acme", Source: grants.SourceGitHubApp, Status: grants.AccountConnected,
		Scopes: []string{}, Metadata: map[string]any{},
	}); err != nil {
		t.Fatal(err)
	}
	realBroker := grants.NewBroker(gstore, grants.BrokerOptions{CacheTTL: -1})
	f.srv.grants = realBroker

	credFrame := func(p node.CredentialRequestPayload) node.Frame {
		raw, _ := json.Marshal(p)
		return node.Frame{ID: "f1", Type: node.FrameCredential, Payload: raw}
	}
	identFrame := func(p node.GitIdentityRequestPayload) node.Frame {
		raw, _ := json.Marshal(p)
		return node.Frame{ID: "f2", Type: node.FrameGitIdentity, Payload: raw}
	}

	insertSandbox := func(id, ws, threadID, projectID, kind string, state protocol.CloudSandboxState) node.NodeIdentity {
		if _, err := f.store.Pool().Exec(ctx, `
			INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, project_id, kind, state, provider, service_id, size, request_id)
			VALUES ($1, $2, $3, $4, $5, $6, 'fake', $7, 'small', $8)
		`, id, ws, threadID, projectID, kind, string(state), svcID, "req-"+id); err != nil {
			t.Fatalf("insert sandbox %s: %v", id, err)
		}
		return node.NodeIdentity{NodeID: sandbox.NodeIDFor(id), WorkspaceID: ws, Kind: "sandbox", MachineID: id}
	}

	// 1. Prebuild sandbox (Kind="prebuild", ThreadID="") MUST be refused for both read & write,
	//    even if it omits ThreadID or forges mainThread.ID!
	prebuildID := insertSandbox("sb_pre_"+randomHex(4), f.teamWS.ID, "", ghProj.ID, string(protocol.CloudSandboxKindPrebuild), protocol.CloudSandboxRunning)
	for _, tid := range []string{"", mainThread.ID} {
		for _, act := range []string{"read", "write"} {
			if _, err := f.srv.HandleNodeFrame(prebuildID, credFrame(node.CredentialRequestPayload{
				Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: tid, Action: act,
			})); err == nil {
				t.Fatalf("prebuild sandbox minted %s credential with thread=%q", act, tid)
			}
		}
	}
	if reply, err := f.srv.HandleNodeFrame(prebuildID, identFrame(node.GitIdentityRequestPayload{ThreadID: mainThread.ID})); err != nil {
		t.Fatalf("prebuild git_identity returned transport error: %v", err)
	} else if ident, ok := reply.(node.GitIdentityPayload); !ok || ident.Login != "" || ident.Reason == "" {
		t.Fatalf("prebuild git_identity must return empty identity with reason, got %+v", reply)
	}

	// 2. Non-running / terminal sandboxes (killed, failed, killing, paused, pausing, creating)
	//    and missing DB rows / wrong-workspace identities MUST all be refused!
	for _, state := range []protocol.CloudSandboxState{
		protocol.CloudSandboxKilled,
		protocol.CloudSandboxFailed,
		protocol.CloudSandboxKilling,
		protocol.CloudSandboxPaused,
		protocol.CloudSandboxPausing,
		protocol.CloudSandboxCreating,
		protocol.CloudSandboxRequested,
		protocol.CloudSandboxResuming,
	} {
		sbRowID := "sb_" + string(state) + "_" + randomHex(4)
		id := insertSandbox(sbRowID, f.teamWS.ID, mainThread.ID, ghProj.ID, string(protocol.CloudSandboxKindThread), state)
		for _, act := range []string{"read", "write"} {
			if _, err := f.srv.HandleNodeFrame(id, credFrame(node.CredentialRequestPayload{
				Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: mainThread.ID, Action: act,
			})); err == nil {
				t.Fatalf("sandbox in state %s minted %s credential", state, act)
			}
		}
		_, _ = f.store.Pool().Exec(ctx, `DELETE FROM cloud_sandboxes WHERE id = $1`, sbRowID)
	}
	missingID := node.NodeIdentity{NodeID: "sandbox-sb_missing", WorkspaceID: f.teamWS.ID, Kind: "sandbox", MachineID: "sb_missing"}
	if _, err := f.srv.HandleNodeFrame(missingID, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: mainThread.ID, Action: "write",
	})); err == nil {
		t.Fatal("missing sandbox DB row must be refused")
	}

	// Start a real live sandbox for mainThread via svc.Ensure (skipping daemon bootstrap wait since
	// we test HandleNodeFrame directly first, then wire a real DaemonClient below).
	st, err := svc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: mainThread.ID, ProjectID: ghProj.ID,
		Kind: protocol.CloudSandboxKindThread, SkipAgentBootstrap: true,
	})
	if err != nil {
		t.Fatalf("Ensure main sandbox: %v", err)
	}
	mainSB := node.NodeIdentity{NodeID: sandbox.NodeIDFor(st.Row.ID), WorkspaceID: f.teamWS.ID, Kind: "sandbox", MachineID: st.Row.ID}

	// Wrong workspace identity claiming mainSB.MachineID must be denied.
	wrongWSID := mainSB
	wrongWSID.WorkspaceID = f.otherWS.ID
	if _, err := f.srv.HandleNodeFrame(wrongWSID, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: mainThread.ID, Action: "read",
	})); err == nil {
		t.Fatal("cross-workspace sandbox identity must be refused")
	}

	// 3. Cross-repo requests, path traversal, no-project thread, folder-only project, and GitLab
	//    project asking for github.com MUST all be denied!
	for _, badPath := range []string{
		"acme/other-secret.git",
		"victim/private.git",
		"acme/widgets/../../acme/secret.git",
		"../acme/widgets.git",
	} {
		if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
			Protocol: "https", Host: "github.com", Path: badPath, ThreadID: mainThread.ID, Action: "read",
		})); err == nil {
			t.Fatalf("cross-repo / traversal path %q must be refused", badPath)
		}
	}
	noProjSB := insertSandbox("sb_noproj_"+randomHex(4), f.teamWS.ID, noProjThread.ID, "", string(protocol.CloudSandboxKindThread), protocol.CloudSandboxRunning)
	if _, err := f.srv.HandleNodeFrame(noProjSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: noProjThread.ID, Action: "read",
	})); err == nil {
		t.Fatal("thread without project must not mint GitHub credentials")
	}
	folderSB := insertSandbox("sb_folder_"+randomHex(4), f.teamWS.ID, folderThread.ID, folderProj.ID, string(protocol.CloudSandboxKindThread), protocol.CloudSandboxRunning)
	if _, err := f.srv.HandleNodeFrame(folderSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: folderThread.ID, Action: "read",
	})); err == nil {
		t.Fatal("folder-only project without RepoURL must not mint GitHub credentials")
	}
	glSBID := "sb_gl_" + randomHex(4)
	glSB := insertSandbox(glSBID, f.teamWS.ID, glThread.ID, glProj.ID, string(protocol.CloudSandboxKindThread), protocol.CloudSandboxRunning)
	if _, err := f.srv.HandleNodeFrame(glSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "team/service.git", ThreadID: glThread.ID, Action: "read",
	})); err == nil {
		t.Fatal("GitLab project sandbox must not mint github.com credentials")
	}
	_, _ = f.store.Pool().Exec(ctx, `DELETE FROM cloud_sandboxes WHERE id = $1`, glSBID)

	// 4. Unrelated/foreign req.ThreadID (another main thread or another parent's side thread) MUST fail closed!
	for _, foreignTID := range []string{otherThread.ID, otherSideThread.ID, "nonexistent-thread-id"} {
		if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
			Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: foreignTID, Action: "read",
		})); err == nil {
			t.Fatalf("foreign ThreadID %q must be refused", foreignTID)
		}
	}

	// 5. Legitimate main thread request for its own project repo succeeds (case-insensitive repo match).
	if reply, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "Acme/Widgets.git", ThreadID: mainThread.ID, Action: "write",
	})); err != nil {
		t.Fatalf("legitimate main thread write failed: %v", err)
	} else if cred, ok := reply.(node.CredentialResultPayload); !ok || gh.Owner(cred.Password) != "creator-gh" ||
		gh.Allowed(cred.Password, "acme/widgets", githubstub.Write, "contents") != 200 {
		t.Fatalf("the main thread must get its creator's own write token (owner %q)", gh.Owner(cred.Password))
	}

	// 6. Active side-thread lease MUST block Action="write" even when TON618_THREAD_ID is UNSET ("")
	//    OR FORGED to the parent thread's ID (mainThread.ID), including when a main lease is also held!
	relMain, err := svc.HoldChecked(ctx, st, "trn_main", "trn_main")
	if err != nil {
		t.Fatalf("HoldChecked main: %v", err)
	}
	relSide, err := svc.HoldSideChecked(ctx, st, "trn_side", "trn_side")
	if err != nil {
		t.Fatalf("HoldSideChecked side: %v", err)
	}
	for _, claimedTID := range []string{"", sideThread.ID, mainThread.ID} {
		if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
			Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: claimedTID, Action: "write",
		})); err == nil {
			t.Fatalf("write credential with claimed ThreadID=%q MUST be refused while side-thread lease is active", claimedTID)
		}
	}
	// Read credentials for the project repo still succeed (strictly ActionRead) while side holds lease.
	if reply, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: sideThread.ID, Action: "read",
	})); err != nil {
		t.Fatalf("side thread read failed: %v", err)
	} else if cred := reply.(node.CredentialResultPayload); gh.Allowed(cred.Password, "acme/widgets", githubstub.Write, "contents") == 200 {
		t.Fatal("a side thread's token can push")
	}
	// Once side-thread lease releases (main still holding), main write succeeds again!
	relSide(ctx)
	if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: mainThread.ID, Action: "write",
	})); err != nil {
		t.Fatalf("main thread write after side release failed: %v", err)
	}
	relMain(ctx)

	// 7. Active side-thread lease ALSO blocks non-GitHub (GitLab) write credentials with forged parent ID!
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.db.SetSecretSealer(box)
	gl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { gitRefsAnswer(w) }))
	defer gl.Close()
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: f.store, Policy: githost.DialPolicy{AllowAllForTests: true},
		GitLabBaseURLOverride: func(string) string { return gl.URL }}))
	if _, err := f.store.SaveUserGitHostToken(ctx, db.GitHostTokenRow{
		UserID: f.creator.ID, Host: "gitlab.example.org", HostKind: string(githost.HostGitLab),
		TokenKind: "pat", AccountLogin: "project_55_bot_abc", AccessToken: "glpat-project-scoped-1234",
		AllowSandbox: true,
	}); err != nil {
		t.Fatal(err)
	}
	glSt, err := svc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: glThread.ID, ProjectID: glProj.ID,
		Kind: protocol.CloudSandboxKindThread, SkipAgentBootstrap: true,
	})
	if err != nil {
		t.Fatalf("Ensure gl sandbox: %v", err)
	}
	glLiveSB := node.NodeIdentity{NodeID: sandbox.NodeIDFor(glSt.Row.ID), WorkspaceID: f.teamWS.ID, Kind: "sandbox", MachineID: glSt.Row.ID}
	relGLSide, err := svc.HoldSideChecked(ctx, glSt, "trn_gl_side", "trn_gl_side")
	if err != nil {
		t.Fatalf("HoldSideChecked gl: %v", err)
	}
	if _, err := f.srv.HandleNodeFrame(glLiveSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "gitlab.example.org", Path: "team/service.git", ThreadID: glThread.ID, Action: "write",
	})); err == nil {
		t.Fatal("GitLab write credential with forged parent ThreadID MUST be refused while side-thread lease is active")
	}
	relGLSide(ctx)
	// Empty ThreadID on GitLab write remains refused; explicit main ThreadID succeeds once side releases.
	if _, err := f.srv.HandleNodeFrame(glLiveSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "gitlab.example.org", Path: "team/service.git", ThreadID: "", Action: "write",
	})); err == nil {
		t.Fatal("GitLab write credential with empty ThreadID must remain refused")
	}
	if _, err := f.srv.HandleNodeFrame(glLiveSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "gitlab.example.org", Path: "team/service.git", ThreadID: glThread.ID, Action: "write",
	})); err != nil {
		t.Fatalf("GitLab main write after side release failed: %v", err)
	}

	// 8. Unset TON618_THREAD_ID MUST still bind {Type: "thread", ID: sb.ThreadID} from DB!
	//    Prove it with real grants.CredentialBroker: workspace has repo:* [read, write], while
	//    mainThread has a more-specific read-only grant repo:acme/widgets [read]. Unsetting
	//    TON618_THREAD_ID MUST NOT drop the thread principal and fall back to workspace write!
	if _, err := gstore.CreateGrant(ctx, f.teamWS.ID, grants.CreateGrantInput{
		Connector: grants.ConnectorGitHub, PrincipalType: grants.PrincipalWorkspace,
		Resource: "repo:*", Actions: []grants.Action{grants.ActionRead, grants.ActionWrite},
	}, "test", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := gstore.CreateGrant(ctx, f.teamWS.ID, grants.CreateGrantInput{
		Connector: grants.ConnectorGitHub, PrincipalType: grants.PrincipalThread, PrincipalID: mainThread.ID,
		Resource: "repo:acme/widgets", Actions: []grants.Action{grants.ActionRead},
	}, "test", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: "", Action: "write",
	})); err == nil {
		t.Fatal("unsetting TON618_THREAD_ID bypassed thread-scoped read-only grant and minted workspace write token!")
	}
	// Read with empty ThreadID still succeeds (bound to mainThread).
	if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: "", Action: "read",
	})); err != nil {
		t.Fatalf("read with empty ThreadID under thread read-only grant failed: %v", err)
	}

	// 9. Live /ws/nodes socket teardown on Kill(): a connected sandbox DaemonClient must be
	//    immediately disconnected, its node token revoked, and subsequent frames refused.
	hub.SetAuthenticator(f.authn.NodeAuthenticator())
	hub.SetFrameHandler(f.srv.HandleNodeFrame)
	ts := httptest.NewServer(f.srv.Router())
	defer ts.Close()

	nodeID := sandbox.NodeIDFor(st.Row.ID)
	nodeTok, err := f.authn.IssueSandboxNodeToken(ctx, f.teamWS.ID, nodeID, st.Row.ID, int64(st.Row.ExecutionSeq), time.Hour)
	if err != nil {
		t.Fatalf("IssueSandboxNodeToken: %v", err)
	}
	dctx, dcancel := context.WithCancel(ctx)
	defer dcancel()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes",
		NodeID:      nodeID,
		WorkspaceID: f.teamWS.ID,
		Kind:        "sandbox",
		MachineID:   st.Row.ID,
		Token:       nodeTok,
		Logger:      discardLogger(),
	})
	runDone := make(chan error, 1)
	go func() { runDone <- client.RunOnce(dctx) }()
	waitDesktopFor(t, 3*time.Second, func() bool {
		_, ok := hub.GetNode(nodeID)
		return ok && client.Connected()
	})

	// While running, live WS RequestCredential succeeds for read on project repo.
	if cred, err := client.RequestCredential(ctx, node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: mainThread.ID, Action: "read",
	}); err != nil || gh.Owner(cred.Password) != "creator-gh" {
		t.Fatalf("live sandbox WS RequestCredential before Kill: cred=%+v err=%v", cred, err)
	}

	// Kill() must disconnect the open /ws/nodes socket and revoke the token so it cannot reconnect.
	if _, err := svc.Kill(ctx, st.Row.ID, seenNow(t, f.store, st.Row.ID), sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, protocol.CloudEndRequest); err != nil {
		t.Fatalf("Kill live sandbox: %v", err)
	}
	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("live sandbox DaemonClient WS was not closed by Kill()")
	}
	waitDesktopFor(t, 3*time.Second, func() bool {
		_, ok := hub.GetNode(nodeID)
		return !ok
	})
	// Reconnecting with the revoked sandbox node token must fail!
	client2 := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes",
		NodeID:      nodeID,
		WorkspaceID: f.teamWS.ID,
		Kind:        "sandbox",
		MachineID:   st.Row.ID,
		Token:       nodeTok,
		Logger:      discardLogger(),
	})
	if err := client2.RunOnce(dctx); err == nil {
		t.Fatal("killed sandbox reconnected with revoked node token")
	}
	// Late frame on the killed sandbox identity is also refused.
	if _, err := f.srv.HandleNodeFrame(mainSB, credFrame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: mainThread.ID, Action: "read",
	})); err == nil {
		t.Fatal("killed sandbox must not mint credentials after Kill()")
	}
}
