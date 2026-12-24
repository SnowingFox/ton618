package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// sharedDisk is a running sandbox that two crew threads of the creator work in (TON-430).
type sharedDisk struct {
	*sharingFixture
	svc           *sandbox.Service
	st            *sandbox.Started
	owner, joined protocol.Thread
	stranger      protocol.Thread // the same captain's, with a sandbox of its own
	onlyUsers     string          // the file that says who may use Cloud, not there = everybody
}

func newSharedDisk(t *testing.T, repoURL string, driver ...func(*fake.Driver) sandbox.Driver) *sharedDisk {
	t.Helper()
	d := &sharedDisk{sharingFixture: newSharingFixture(t)}
	ctx := context.Background()
	svcID := fmt.Sprintf("svc_shared_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})
	t.Cleanup(drv.Close)
	if _, err := d.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = d.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.ShareCrew = "e2b", true
	d.onlyUsers = filepath.Join(t.TempDir(), "only-users")
	cfg.OnlyUsersFile = d.onlyUsers
	d.svc = sandbox.New(sandbox.Options{Store: d.store, Config: cfg, Scope: svcID, Tokens: d.authn, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
		Nodes: hubSandboxNodes{hub: d.srv.nodeHub},
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("unrelated test service")
			}
			if len(driver) > 0 && driver[0] != nil {
				return driver[0](drv), nil
			}
			return drv, nil
		}}})
	if err := d.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	d.srv.SetCloud(d.svc)
	proj, err := d.store.CreateProject(ctx, protocol.Project{WorkspaceID: d.teamWS.ID, Name: "Widgets", TargetID: "tgt-" + d.teamWS.ID, Cwd: "/srv/widgets",
		RepoURL: repoURL, DefaultBranch: "main", CreatedByUserID: d.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.EnsureCloudTarget(ctx, d.teamWS.ID); err != nil {
		t.Fatal(err)
	}
	create := func(in protocol.Thread) protocol.Thread {
		in.WorkspaceID, in.ProjectID, in.TargetID = d.teamWS.ID, proj.ID, db.CloudTargetID(d.teamWS.ID)
		in.CreatedByUserID, in.Visibility, in.Harness = d.creator.ID, "workspace", protocol.HarnessClaudeCode
		in.EditorUserIDs = []string{d.editor.ID}
		th, err := d.store.CreateThread(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	captain := create(protocol.Thread{Title: "captain", IsCaptain: true})
	d.owner = create(protocol.Thread{Title: "owner", CaptainID: captain.ID})
	d.joined = create(protocol.Thread{Title: "joined", CaptainID: captain.ID})
	d.stranger = create(protocol.Thread{Title: "stranger", CaptainID: captain.ID})
	d.st, err = d.svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: d.teamWS.ID, OwnerUserID: d.creator.ID, ThreadID: d.owner.ID, ProjectID: proj.ID,
		Kind: protocol.CloudSandboxKindThread, SkipAgentBootstrap: true})
	if err != nil {
		t.Fatal(err)
	}
	d.sql(`UPDATE cloud_sandboxes SET settings_version = 1 WHERE id = $1`, d.st.Row.ID)
	if err := d.store.JoinCloudSandbox(ctx, d.st.Row.ID, d.joined.ID, 2); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *sharedDisk) sql(q string, args ...any) {
	d.t.Helper()
	if _, err := d.store.Pool().Exec(context.Background(), q, args...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *sharedDisk) row() db.CloudSandboxRow {
	d.t.Helper()
	r, err := d.store.GetCloudSandbox(context.Background(), d.st.Row.ID)
	if err != nil {
		d.t.Fatal(err)
	}
	return r
}

// opens asks for a shell session: whether the sandbox is there for this person, and whether they may write.
func (d *sharedDisk) opens(token string) (sees, writes bool) {
	d.t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/ws/cloud/sandboxes/"+d.st.Row.ID+"/shell", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Workspace-ID", d.teamWS.ID)
	d.srv.authMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _, writes, sees = d.srv.authorizeCloudSandboxWS(w, r, d.st.Row.ID)
	})).ServeHTTP(httptest.NewRecorder(), req)
	return sees, writes
}

// The right on one thread is not enough for a disk with the work of several (TH-2784's rule for TON-430).
func TestASharedDiskNeedsTheRightOnEveryThread(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	want := func(when, who, token string, sees, writes bool) {
		t.Helper()
		if s, w := d.opens(token); s != sees || w != writes {
			t.Errorf("%s, %s: sees %v writes %v, want %v %v", when, who, s, w, sees, writes)
		}
	}
	want("both open", "creator", d.creatorTok, true, true)
	want("both open", "editor", d.editorTok, true, true)
	want("both open", "viewer", d.viewerTok, true, false)

	d.sql(`UPDATE threads SET editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	want("editor of one", "editor", d.editorTok, true, false)

	d.sql(`UPDATE threads SET visibility = 'private' WHERE id = $1`, d.joined.ID)
	want("one is private", "creator", d.creatorTok, true, true)
	want("one is private", "editor", d.editorTok, false, false)
	want("one is private", "admin", d.adminTok, false, false)

	// Leaving takes nothing off the disk.
	if _, err := d.store.LeaveCloudSandbox(context.Background(), d.st.Row.ID, d.joined.ID, "", true); err != nil {
		t.Fatal(err)
	}
	want("the private one left", "editor", d.editorTok, false, false)

	if _, err := d.store.DeleteThreadTree(context.Background(), d.joined.ID, nil); err != nil {
		t.Fatal(err)
	}
	want("the private one is deleted", "creator", d.creatorTok, false, false)
}

// A session that is open is asked again when any thread on the disk changes, and closes.
func TestOpenSessionsOfASharedDiskAreCheckedAgain(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	closed := false
	p := auth.Principal{Kind: auth.PrincipalUser, UserID: d.editor.ID, WorkspaceID: d.teamWS.ID}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), p))
	c := cloudCaller{p: p, workspaceID: d.teamWS.ID, userID: d.editor.ID}
	defer d.srv.registerCloudWS(req, c, d.owner.ID, d.st.Row.ID, d.srv.cloudWSThreadRevalidator(req, d.row(), c), func() { closed = true })()

	if d.srv.recheckCloudWSThread(d.joined.ID); closed {
		t.Fatal("it closed although nothing changed")
	}
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.stranger.ID)
	if d.srv.recheckCloudWSThread(d.stranger.ID); closed {
		t.Fatal("a thread that never worked there closed it")
	}
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	if d.srv.recheckCloudWSThread(d.joined.ID); !closed {
		t.Fatal("it stays open for somebody who may not see one of the threads")
	}
}

// Each thread asks as itself. Nobody writes while a read-only side thread runs there, on this server or another.
func TestThreadsOfASharedSandboxAskForCredentialsAsThemselves(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	gh := d.connectGitHub(t, d.creator.ID, "creator-gh")
	gh.SetRepo(githubstub.Repo{FullName: "acme/widgets", Private: true, Access: map[string]githubstub.Perm{"creator-gh": githubstub.Write}})
	gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	gstore := grants.NewStore(d.store, grants.StoreOptions{})
	gstore.RegisterConnector(grants.NewGitHubConnector(grants.NoHostGitHubResolver))
	if _, err := gstore.UpsertAccount(ctx, grants.Account{WorkspaceID: d.teamWS.ID, Connector: grants.ConnectorGitHub, AccountLabel: "app:acme",
		Source: grants.SourceGitHubApp, Status: grants.AccountConnected, Scopes: []string{}, Metadata: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	d.srv.grants = grants.NewBroker(gstore, grants.BrokerOptions{CacheTTL: -1})
	side, err := d.store.CreateThread(ctx, protocol.Thread{WorkspaceID: d.teamWS.ID, ProjectID: d.joined.ProjectID, TargetID: d.joined.TargetID, ParentThreadID: d.joined.ID,
		CreatedByUserID: d.creator.ID, Visibility: "workspace", Title: "side", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	id := node.NodeIdentity{NodeID: sandbox.NodeIDFor(d.st.Row.ID), WorkspaceID: d.teamWS.ID, Kind: "sandbox", MachineID: d.st.Row.ID}
	ask := func(thread, action string) error {
		raw, _ := json.Marshal(node.CredentialRequestPayload{Protocol: "https", Host: "github.com", Path: "acme/widgets.git", ThreadID: thread, Action: action})
		_, err := d.srv.HandleNodeFrame(id, node.Frame{ID: "f", Type: node.FrameCredential, Payload: raw})
		return err
	}
	check := func(when, thread, action string, want bool) {
		t.Helper()
		if err := ask(thread, action); (err == nil) != want {
			t.Errorf("%s, %s: %v, want allowed %v", when, action, err, want)
		}
	}
	check("the owner", d.owner.ID, "write", true)
	check("the one that joined", d.joined.ID, "write", true)
	check("its side thread", side.ID, "read", true)
	check("its side thread", side.ID, "write", false)
	check("a thread of another sandbox", d.stranger.ID, "read", false)
	check("nobody named", "", "read", false)

	// The side thread's turn runs on another server.
	hold := db.CloudHold{SandboxID: d.st.Row.ID, Server: "another", Number: 1, Holder: "side-turn", Side: true}
	if _, err := d.store.TakeCloudHold(ctx, hold, true); err != nil {
		t.Fatal(err)
	}
	for _, th := range []string{d.owner.ID, d.joined.ID} {
		check("while a side thread runs", th, "write", false)
		check("while a side thread runs", th, "read", true)
	}
	if _, _, err := d.store.GiveBackCloudHold(ctx, hold, db.CloudSandboxPatch{}); err != nil {
		t.Fatal(err)
	}
	check("after the side thread", d.joined.ID, "write", true)

	if _, err := d.store.LeaveCloudSandbox(ctx, d.st.Row.ID, d.joined.ID, "", true); err != nil {
		t.Fatal(err)
	}
	check("after it left", d.joined.ID, "read", false)
	d.sql(`UPDATE threads SET visibility = 'private' WHERE id = $1`, d.joined.ID)
	check("the disk no longer fits", d.owner.ID, "read", false)
}

func TestAgentsSeeTheSandboxTheyWorkIn(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	for name, tc := range map[string]struct {
		thread string
		want   bool
	}{"owner": {d.owner.ID, true}, "joined": {d.joined.ID, true}, "stranger": {d.stranger.ID, false}} {
		c := cloudCaller{p: auth.Principal{Kind: auth.PrincipalTurn, ThreadID: tc.thread, WorkspaceID: d.teamWS.ID}, workspaceID: d.teamWS.ID, turnThread: tc.thread}
		if see, full, manage := d.srv.sandboxAccess(ctx, c, d.row()); see != tc.want || full != tc.want || manage {
			t.Errorf("%s: see %v full %v manage %v", name, see, full, manage)
		}
	}
}

// Whoever can open one of the threads learns that its sandbox runs, or was lost, but not which other thread it belongs to.
func TestASharedSandboxNamesNoThreadThatTheReaderCannotOpen(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}', title = 'secret plan' WHERE id = $1`, d.owner.ID)
	paths := []string{"/api/cloud/sandboxes?threadId=" + d.joined.ID, "/api/threads/" + d.joined.ID + "/sandbox", "/api/cloud/sandboxes/" + d.st.Row.ID}
	look := func(when string) {
		t.Helper()
		for who, token := range map[string]string{"viewer": d.viewerTok, "editor": d.editorTok, "admin": d.adminTok} {
			for _, path := range paths {
				rec := d.do(token, d.teamWS.ID, http.MethodGet, path, nil)
				if body := rec.Body.String(); strings.Contains(body, d.owner.ID) || strings.Contains(body, "secret plan") || (d.owner.Code != "" && strings.Contains(body, `"`+d.owner.Code+`"`)) {
					t.Errorf("%s, %s, GET %s names the private thread: %d %s", when, who, path, rec.Code, body)
				}
			}
		}
	}
	look("running")
	if rec := d.do(d.viewerTok, d.teamWS.ID, http.MethodGet, paths[0], nil); !strings.Contains(rec.Body.String(), d.st.Row.ID) {
		t.Errorf("the reader of the joined thread does not find its sandbox: %s", rec.Body)
	}
	// Nor does a search answer whether it is the one they name.
	for _, q := range []string{d.owner.ID, d.owner.Code, strings.ToLower(d.owner.Code)} {
		if rec := d.do(d.viewerTok, d.teamWS.ID, http.MethodGet, paths[0]+"&q="+url.QueryEscape(q), nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), d.st.Row.ID) {
			t.Errorf("a search for %q finds the sandbox: %d %s", q, rec.Code, rec.Body)
		}
	}
	if rec := d.do(d.viewerTok, d.teamWS.ID, http.MethodGet, paths[0]+"&q="+d.st.Row.ID, nil); !strings.Contains(rec.Body.String(), d.st.Row.ID) {
		t.Errorf("a search for the sandbox itself does not find it: %s", rec.Body)
	}
	d.sql(`UPDATE cloud_sandboxes SET state = 'killed', use_count = 1, end_permit = 'gone', end_permit_use = 1, end_reason = 'lost', ended_at = NOW() WHERE id = $1`, d.st.Row.ID)
	look("lost")
	if rec := d.do(d.viewerTok, d.teamWS.ID, http.MethodGet, paths[0], nil); !strings.Contains(rec.Body.String(), `"workLost":true`) {
		t.Errorf("the reader of the joined thread does not hear that its work is lost: %s", rec.Body)
	}
}

// Time and cost of a shared sandbox stand on the thread it belongs to, once. The others hear how it is doing.
func TestTimeOfASharedSandboxCountsOnce(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	d.sql(`UPDATE cloud_sandboxes SET run_seconds = 3600, cost_micros = 5000 WHERE id = $1`, d.st.Row.ID)
	usage := func(token, thread string) (out protocol.CloudThreadUsage) {
		t.Helper()
		rec := d.do(token, d.teamWS.ID, http.MethodGet, "/api/threads/"+thread+"/cloud-usage", nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out
	}
	if u := usage(d.creatorTok, d.owner.ID); u.Sandboxes != 1 || u.RunSeconds != 3600 || u.CostMicros != 5000 {
		t.Errorf("the owner thread: %+v", u)
	}
	u := usage(d.creatorTok, d.joined.ID)
	if u.Sandboxes != 0 || u.Runs != 0 || u.RunSeconds != 0 || u.CostMicros != 0 {
		t.Errorf("the thread that joined counts it again: %+v", u)
	}
	if u.Latest == nil || u.Latest.ID != d.st.Row.ID {
		t.Errorf("the thread that joined does not see its sandbox: %+v", u.Latest)
	}
	// The sandbox's own thread is not deleted, only private: its person's view must not depend on which thread was asked.
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}', created_by_user_id = $2 WHERE id = $1`, d.owner.ID, d.editor.ID)
	if v := usage(d.creatorTok, d.joined.ID).Latest; v == nil || v.ThreadID != "" || v.Thread != nil || v.CostMicros != 0 {
		t.Errorf("somebody who can't open the sandbox's thread sees it in full: %+v", v)
	}
}

// Who hears about a sandbox by asking for a thread's: whoever works there, and whoever left work there. Nobody else, or a
// thread with its own new sandbox would hear that "its" sandbox is lost.
func TestOnlyThreadsWithWorkInASandboxFindIt(t *testing.T) {
	for name, tc := range map[string]struct{ leaves, saved, want bool }{
		"works there":        {false, false, true},
		"left, not saved":    {true, false, true},
		"left, proven saved": {true, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newSharedDisk(t, "https://github.com/acme/widgets.git")
			if tc.leaves {
				if left, err := d.store.LeaveCloudSandbox(context.Background(), d.st.Row.ID, d.joined.ID, "", tc.saved); err != nil || !left {
					t.Fatalf("leave = %v, %v", left, err)
				}
			}
			for _, state := range []string{"running", "killed"} {
				if state == "killed" {
					d.sql(`UPDATE cloud_sandboxes SET state = 'killed', use_count = 1, end_permit = 'gone', end_permit_use = 1, end_reason = 'lost', ended_at = NOW() WHERE id = $1`, d.st.Row.ID)
				}
				for who, token := range map[string]string{"creator": d.creatorTok, "viewer": d.viewerTok} {
					rec := d.do(token, d.teamWS.ID, http.MethodGet, "/api/cloud/sandboxes?threadId="+d.joined.ID, nil)
					if got := strings.Contains(rec.Body.String(), d.st.Row.ID); got != tc.want {
						t.Errorf("%s, %s: finds it %v, want %v", state, who, got, tc.want)
					}
				}
			}
		})
	}
}

// Another captain for one thread must not clear the Drive folder that the others use, nor depend on who asked for it.
func TestAThreadWithANewCaptainLeavesTheSharedSandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{Kind: auth.PrincipalUser, UserID: d.viewer.ID, WorkspaceID: d.teamWS.ID})
	d.sql(`UPDATE threads SET visibility = 'private' WHERE id = $1`, d.owner.ID) // whoever asks can't open every thread
	left, err := d.srv.leavesSharedSandbox(ctx, d.joined)
	if err != nil || !left {
		t.Fatalf("leaves = %v, %v", left, err)
	}
	if works, err := d.store.ThreadWorksInSandbox(ctx, d.st.Row.ID, d.joined.ID); err != nil || works {
		t.Fatalf("it still works there: %v, %v", works, err)
	}
	if r := d.row(); r.State != protocol.CloudSandboxRunning || r.ThreadID != d.owner.ID {
		t.Fatalf("the sandbox of the other thread is %s, of %s", r.State, r.ThreadID)
	}
	if left, err := d.srv.leavesSharedSandbox(ctx, d.owner); err != nil || left {
		t.Fatalf("the last one: leaves = %v, %v, want its folder cleared as before", left, err)
	}
}

// The server's own work in a sandbox goes on when the caller may not open one of the threads. A caller's own look does not.
func TestTheServersOwnWorkDoesNotDependOnTheCaller(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	for name, tc := range map[string]struct {
		user string
		want bool
	}{"creator": {d.creator.ID, true}, "editor of one": {d.editor.ID, false}} {
		p := auth.Principal{Kind: auth.PrincipalUser, UserID: tc.user, WorkspaceID: d.teamWS.ID}
		if ok, err := d.srv.readsSandboxDisk(context.Background(), p, d.row()); err != nil || ok != tc.want {
			t.Errorf("%s reads the disk: %v, %v, want %v", name, ok, err, tc.want)
		}
	}
}

// What runs on a port can show every file on the disk, so on a shared one a link alone opens nothing.
func TestAPortOfASharedDiskNeedsEveryThread(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	sees := func(token, workspace string) bool {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/sandbox-preview/x/", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if workspace != "" {
			req.Header.Set("X-Workspace-ID", workspace)
		}
		return d.srv.seesPortPreview(httptest.NewRecorder(), req, d.row())
	}
	check := func(when, who, token, workspace string, want bool) {
		t.Helper()
		if got := sees(token, workspace); got != want {
			t.Errorf("%s, %s (workspace %q): %v, want %v", when, who, workspace, got, want)
		}
	}
	for _, ws := range []string{"", d.teamWS.ID} {
		check("both open", "nobody", "", ws, false)
		check("both open", "creator", d.creatorTok, ws, true)
		check("both open", "viewer", d.viewerTok, ws, true)
		check("both open", "somebody from outside", d.outsideTok, ws, false)
	}
	// The same rule for a caller that names no workspace at all.
	for who, tc := range map[string]struct {
		user string
		want bool
	}{"viewer": {d.viewer.ID, true}, "somebody from outside": {d.outsider.ID, false}} {
		if ok, err := d.srv.opensEveryThreadOf(context.Background(), auth.Principal{Kind: auth.PrincipalUser, UserID: tc.user}, d.row()); err != nil || ok != tc.want {
			t.Errorf("%s without a workspace: %v, %v, want %v", who, ok, err, tc.want)
		}
	}
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	check("one is private", "viewer", d.viewerTok, d.teamWS.ID, false)
	check("one is private", "creator", d.creatorTok, d.teamWS.ID, true)
}

// One thread's turn on a shared sandbox keeps nobody else from being archived or moved. Its own turns still do, and so do
// those of its side threads. A branch is only switched while nobody works there: it may be the same folder.
func TestTheTurnOfOneThreadDoesNotHoldTheOthersOfASharedSandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	side, err := d.store.CreateThread(ctx, protocol.Thread{WorkspaceID: d.teamWS.ID, ProjectID: d.owner.ProjectID, TargetID: d.owner.TargetID, Title: "side", ParentThreadID: d.owner.ID,
		CreatedByUserID: d.creator.ID, Visibility: "workspace", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	hold := func(threadID string) func() {
		t.Helper()
		turn := ""
		if threadID != "" {
			rec, err := d.store.CreateTurn(ctx, protocol.TurnRecord{ID: "tu-" + randomHex(6), ThreadID: threadID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning})
			if err != nil {
				t.Fatal(err)
			}
			turn = rec.ID
		}
		release, err := d.svc.HoldChecked(ctx, &sandbox.Started{Row: d.row()}, turn, turn)
		if err != nil {
			t.Fatal(err)
		}
		return func() { release(ctx) }
	}
	for name, tc := range map[string]struct {
		holds                 []string
		owner, joined, others bool
	}{
		"nobody":                   {nil, false, false, false},
		"the owner":                {[]string{d.owner.ID}, true, false, true},
		"the owner's side chat":    {[]string{side.ID}, true, false, true},
		"the one that joined":      {[]string{d.joined.ID}, false, true, true},
		"both":                     {[]string{d.owner.ID, d.joined.ID}, true, true, true},
		"somebody nobody can tell": {[]string{""}, true, true, true},
	} {
		var releases []func()
		for _, id := range tc.holds {
			releases = append(releases, hold(id))
		}
		if got := d.srv.hasActiveTurnOrSideTurn(ctx, d.owner); got != tc.owner {
			t.Errorf("%s works: the owner is held %v, want %v", name, got, tc.owner)
		}
		if got := d.srv.hasActiveTurnOrSideTurn(ctx, d.joined); got != tc.joined {
			t.Errorf("%s works: the one that joined is held %v, want %v", name, got, tc.joined)
		}
		for _, th := range []protocol.Thread{d.owner, d.joined} {
			if got := !d.mayChangeFolder(th); got != tc.others {
				t.Errorf("%s works: a branch of %s waits %v, want %v", name, th.Title, got, tc.others)
			}
		}
		for _, release := range releases {
			release()
		}
	}

	release := hold(d.owner.ID)
	defer release()
	archive := func(id string) int {
		return d.do(d.creatorTok, d.teamWS.ID, http.MethodPatch, "/api/threads/"+id, map[string]any{"archived": true}).Code
	}
	if code := archive(d.owner.ID); code != http.StatusConflict {
		t.Errorf("a thread with a running turn is archived: %d", code)
	}
	if code := archive(d.joined.ID); code != http.StatusOK {
		t.Errorf("the thread that has no turn is not archived: %d", code)
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		works, err := d.store.ThreadWorksInSandbox(ctx, d.st.Row.ID, d.joined.ID)
		if err == nil && !works {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the archived thread still works in the sandbox: %v, %v", works, err)
		}
	}
	if r := d.row(); r.State != protocol.CloudSandboxRunning || r.BusyHolder == "" {
		t.Errorf("the turn of the other thread lost its sandbox: %s, held by %q", r.State, r.BusyHolder)
	}
}

// A turn that another server runs in the shared sandbox counts like one of this server.
func TestTurnsOfAnotherServerCountInASharedSandbox(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	turn, err := d.store.CreateTurn(ctx, protocol.TurnRecord{ID: "tu-" + randomHex(6), ThreadID: d.owner.ID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning})
	if err != nil {
		t.Fatal(err)
	}
	hold := db.CloudHold{SandboxID: d.st.Row.ID, Server: "second", Number: 1, Holder: turn.ID}
	if _, err := d.store.TakeCloudHold(ctx, hold, true); err != nil {
		t.Fatal(err)
	}
	look := func(when string, owner, joined, checkout bool) {
		t.Helper()
		if got := d.srv.hasActiveTurnOrSideTurn(ctx, d.owner); got != owner {
			t.Errorf("%s: the owner is held %v, want %v", when, got, owner)
		}
		if got := d.srv.hasActiveTurnOrSideTurn(ctx, d.joined); got != joined {
			t.Errorf("%s: the one that joined is held %v, want %v", when, got, joined)
		}
		if got := !d.mayChangeFolder(d.joined); got != checkout {
			t.Errorf("%s: a branch waits %v, want %v", when, got, checkout)
		}
	}
	look("it runs", true, false, true)
	d.sql(`UPDATE cloud_sandbox_holds SET seen_at = NOW() - INTERVAL '1 minute' WHERE sandbox_id = $1`, d.st.Row.ID)
	look("that server is gone", false, false, false)
}

// mayChangeFolder asks for the right to switch a branch in the sandbox of a thread, and gives it back.
func (d *sharedDisk) mayChangeFolder(th protocol.Thread) bool {
	d.t.Helper()
	done, err := d.srv.keepTurnsOutOfSandbox(context.Background(), th)
	if err != nil && !errors.Is(err, db.ErrConflict) {
		d.t.Fatal(err)
	}
	if err == nil {
		done()
	}
	return err == nil
}

// A switch of the branch and a new turn never overlap, whoever comes first and on whichever server.
func TestABranchSwitchKeepsNewTurnsOut(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	ctx := context.Background()
	hold := db.CloudHold{SandboxID: d.st.Row.ID, Server: "second", Number: 1, Holder: "tu-1"}
	done, err := d.srv.keepTurnsOutOfSandbox(ctx, d.owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.store.TakeCloudHold(ctx, hold, true); !errors.Is(err, db.ErrConflict) {
		t.Errorf("a turn on another server starts during the switch: %v", err)
	}
	if _, err := d.svc.HoldChecked(ctx, &sandbox.Started{Row: d.row()}, "tu-2", ""); !errors.Is(err, db.ErrConflict) {
		t.Errorf("a turn on this server starts during the switch: %v", err)
	}
	if d.mayChangeFolder(d.joined) {
		t.Error("two switches at once")
	}
	done()
	if _, err := d.store.TakeCloudHold(ctx, hold, true); err != nil {
		t.Errorf("a turn after the switch: %v", err)
	}
	if d.mayChangeFolder(d.joined) {
		t.Error("a switch while a turn on another server runs")
	}
}
