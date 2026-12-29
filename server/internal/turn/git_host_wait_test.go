package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// gitWaitEnv is a Cloud thread on a github.com project whose host answers what the test says. Everything is
// in the real database, so a second server finds what the first one left.
type gitWaitEnv struct {
	*holdEnv
	svc  *sandbox.Service
	drv  *fake.Driver
	mach *machineShellTarget
	th   protocol.Thread

	mu     sync.Mutex
	answer func(asked int) (turn.GitAccess, error)
	asked  []string // persons
	early  int      // sandboxes that existed while the host had not answered
}

var (
	githubAway  = &turn.GitHostProblem{Message: "github.com didn't answer. Try again", Host: "github.com", Away: true, Err: context.DeadlineExceeded}
	mayRead     = turn.GitAccess{Usable: true}
	awayForever = func(int) (turn.GitAccess, error) { return turn.GitAccess{}, githubAway }
)

const waitingLine = "Waiting for github.com to answer"

// waitBilling is the billing of the next newGitWaitEnv (nil = none).
var waitBilling sandbox.Billing

func newGitWaitEnv(t *testing.T, answer func(int) (turn.GitAccess, error), mutate ...func(*sandbox.Config)) *gitWaitEnv {
	t.Helper()
	remote := bareRemote(t)
	t.Cleanup(turn.SetGitWaitForTest(30*time.Millisecond, 30*time.Millisecond, 20*time.Second))
	ctx := context.Background()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &gitWaitEnv{holdEnv: newHoldEnv(t), mach: &machineShellTarget{home: home}, answer: answer}

	id := fmt.Sprintf("svc_wait_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: 50 * time.Millisecond})
	t.Cleanup(drv.Close)
	e.drv = drv
	if _, err := e.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: id, Name: id, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, id)
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, id)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	for _, fn := range mutate {
		fn(&cfg)
	}
	e.svc = sandbox.New(sandbox.Options{Store: e.store, Config: cfg, Billing: waitBilling, Scope: "wait-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != id {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		Tokens: cloudTokens{}, Nodes: cloudNodesUp{}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example"})
	if err := e.svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := e.store.EnsureCloudTarget(ctx, e.ws); err != nil {
		t.Fatal(err)
	}
	proj, err := e.store.CreateProject(ctx, protocol.Project{WorkspaceID: e.ws, Name: "skills", RepoURL: remote, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = e.store.Pool().Exec(context.Background(), `DELETE FROM projects WHERE id = $1`, proj.ID)
	})
	e.th, err = e.store.CreateThread(ctx, protocol.Thread{WorkspaceID: e.ws, TargetID: db.CloudTargetID(e.ws), ProjectID: proj.ID, Title: "wait", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, CreatedByUserID: db.DefaultUserID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = e.store.DeleteThread(context.Background(), e.th.ID) })
	return e
}

// server is holdEnv.server with Cloud, a model route and the Git host.
func (e *gitWaitEnv) server() *turn.Coordinator {
	e.t.Helper()
	c := e.serverWith(e.store, e.mach)
	c.SetCloud(e.svc, nil)
	c.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo { return cloudBYOK })
	c.SetTurnTokenIssuer(&senderIssuer{})
	c.SetGitAccessSource(func(_ context.Context, in turn.GitAccessInput) (turn.GitAccess, error) {
		boxes := e.sandboxes()
		e.mu.Lock()
		defer e.mu.Unlock()
		e.asked = append(e.asked, in.PersonID)
		a, err := e.answer(len(e.asked))
		if err != nil {
			e.early += boxes
		}
		return a, err
	})
	return c
}

func (e *gitWaitEnv) sandboxes() (n int) {
	if err := e.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM cloud_sandboxes WHERE thread_id = $1`, e.th.ID).Scan(&n); err != nil {
		e.t.Error(err)
	}
	return n
}

func (e *gitWaitEnv) say(answer func(int) (turn.GitAccess, error)) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answer = answer
}

func (e *gitWaitEnv) persons() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.asked)
}

func (e *gitWaitEnv) start(c *turn.Coordinator) protocol.TurnRecord {
	e.t.Helper()
	tr, err := c.StartTurn(context.Background(), e.th.ID, turn.StartTurnInput{Message: "work", UserID: db.DefaultUserID})
	if err != nil {
		e.t.Fatal(err)
	}
	return tr
}

func (e *gitWaitEnv) line() string {
	th, err := e.store.GetThread(context.Background(), e.th.ID)
	if err != nil {
		e.t.Error(err)
	}
	if th.CheckoutStatus == nil {
		return ""
	}
	return th.CheckoutStatus.Step
}

// waits returns once the turn waits for its Git host.
func (e *gitWaitEnv) waits() { e.t.Helper(); e.waitsFor(waitingLine) }

func (e *gitWaitEnv) waitsFor(line string) {
	e.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if e.line() == line {
			return
		}
	}
	e.t.Fatalf("the thread says %q", e.line())
}

// ends returns the turn once it is over, with what the thread shows then.
func (e *gitWaitEnv) ends(c *turn.Coordinator, id string) (protocol.TurnRecord, *protocol.ThreadCheckoutStatus) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.WaitThreadIdle(ctx, e.th.ID); err != nil {
		e.t.Fatal(err)
	}
	tr, err := e.store.GetTurn(ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	th, err := e.store.GetThread(ctx, e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return tr, th.CheckoutStatus
}

// cutWithRetry: the turn ended as one that a server stop cut before its agent began, without a sandbox.
func (e *gitWaitEnv) cutWithRetry(c *turn.Coordinator, id string) {
	e.t.Helper()
	tr, shows := e.ends(c, id)
	if tr.Status != protocol.TurnStatusCancelled || tr.ErrorCode != turn.ServerRestartedCode || tr.UserMessage != "work" || shows != nil || e.sandboxes() != 0 {
		e.t.Errorf("turn %s %s, thread shows %+v, %d sandboxes", tr.Status, tr.ErrorCode, shows, e.sandboxes())
	}
}

// The host answers on the third question, the second one after the wait began. Only then a sandbox starts.
func TestCloudTurnWaitsForItsGitHost(t *testing.T) {
	e := newGitWaitEnv(t, func(asked int) (turn.GitAccess, error) {
		if asked < 3 {
			return turn.GitAccess{}, githubAway
		}
		return mayRead, nil
	})
	c := e.server()
	tr := e.start(c)
	if id := e.waitStarted(); id != tr.ID {
		t.Errorf("turn %s started, want %s", id, tr.ID)
	}
	e.finish <- struct{}{}
	got, _ := e.ends(c, tr.ID)
	persons := e.persons()
	if got.Status != protocol.TurnStatusCompleted || e.sandboxes() != 1 || e.early != 0 || len(persons) < 3 {
		t.Errorf("turn %s %q, %d sandboxes, %d before the answer, asked for %v", got.Status, got.ErrorMessage, e.sandboxes(), e.early, persons)
	}
	if slices.ContainsFunc(persons, func(p string) bool { return p != db.DefaultUserID }) {
		t.Errorf("asked for %v", persons)
	}
}

// After the longest wait the turn ends as it did before there was one, and Retry works.
func TestGitHostStaysAway(t *testing.T) {
	e := newGitWaitEnv(t, awayForever)
	turn.SetGitWaitForTest(30*time.Millisecond, 30*time.Millisecond, 400*time.Millisecond) // the env restores it
	c := e.server()
	tr := e.start(c)
	e.waits()
	got, shows := e.ends(c, tr.ID)
	if got.Status != protocol.TurnStatusFailed || got.ErrorCode != turn.ErrorCodeCheckoutFailed || !strings.Contains(got.ErrorMessage, "github.com didn't answer. Try again") || e.sandboxes() != 0 {
		t.Errorf("turn %s %s %q, %d sandboxes", got.Status, got.ErrorCode, got.ErrorMessage, e.sandboxes())
	}
	if shows == nil || shows.Phase != protocol.CheckoutPhaseError || shows.Fix != protocol.CheckoutFixRetry {
		t.Errorf("the thread shows %+v", shows)
	}
	e.say(func(int) (turn.GitAccess, error) { return mayRead, nil })
	again, err := c.RetryCheckout(context.Background(), e.th.ID, turn.StartTurnInput{UserID: db.DefaultUserID})
	if err != nil || again.UserMessage != "work" {
		t.Fatalf("Retry: %+v, %v", again, err)
	}
	e.waitStarted()
}

// What the host says about access ends the turn at once: before a wait, and in the middle of one. The same
// goes for problems that asking again can't solve.
func TestARefusalNeedsNoWait(t *testing.T) {
	noAccess := func() (turn.GitAccess, error) {
		return turn.GitAccess{Message: "Ada has no access", Fix: protocol.CheckoutFixRetry}, nil
	}
	left := func() (turn.GitAccess, error) {
		return turn.GitAccess{Usable: true, Left: "Ada is no longer in this workspace"}, nil // a public repository
	}
	changed := func() (turn.GitAccess, error) {
		return turn.GitAccess{}, &turn.GitHostProblem{Message: "the account changed", Host: "github.com", Err: errors.New("changed")}
	}
	for name, c := range map[string]struct {
		away   int
		answer func() (turn.GitAccess, error)
		says   string
	}{
		"at once":                   {0, noAccess, "Ada has no access"},
		"after a wait":              {2, noAccess, "Ada has no access"},
		"removed during the wait":   {2, left, "Ada is no longer in this workspace"},
		"a problem that won't pass": {0, changed, "the account changed"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newGitWaitEnv(t, func(asked int) (turn.GitAccess, error) {
				if asked <= c.away {
					return turn.GitAccess{}, githubAway
				}
				return c.answer()
			})
			s := e.server()
			got, _ := e.ends(s, e.start(s).ID)
			if got.Status != protocol.TurnStatusFailed || !strings.Contains(got.ErrorMessage, c.says) || len(e.persons()) != c.away+1 || e.sandboxes() != 0 {
				t.Errorf("turn %s %q, asked %d times, %d sandboxes", got.Status, got.ErrorMessage, len(e.persons()), e.sandboxes())
			}
		})
	}
}

// Somebody who may not write in the thread any more doesn't get their turn when the host is back.
func TestSenderLosesTheThreadDuringTheWait(t *testing.T) {
	e := newGitWaitEnv(t, awayForever)
	c := e.server()
	c.SetQueuedSenderCheck(func(context.Context, protocol.Thread, string) error { return turn.ErrSenderLostAccess })
	tr := e.start(c)
	e.waits()
	e.say(func(int) (turn.GitAccess, error) { return mayRead, nil })
	if got, _ := e.ends(c, tr.ID); got.Status != protocol.TurnStatusFailed || !strings.Contains(got.ErrorMessage, "can no longer write") || e.sandboxes() != 0 {
		t.Errorf("turn %s %q, %d sandboxes", got.Status, got.ErrorMessage, e.sandboxes())
	}
}

// Stop ends the wait at once, also while a question is on its way. A message sent meanwhile was stored, and
// becomes the next turn.
func TestStopAndAMessageDuringTheWait(t *testing.T) {
	e := newGitWaitEnv(t, awayForever)
	c := e.server()
	ctx := context.Background()
	tr := e.start(c)
	e.waits()
	res, err := c.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID})
	if err != nil || res.Queued == nil {
		t.Fatalf("send = %+v, %v, want it stored", res, err)
	}
	if q, err := e.store.ListThreadQueuedMessages(ctx, e.th.ID); err != nil || len(q) != 1 {
		t.Fatalf("in the database: %+v, %v", q, err)
	}
	reached := make(chan struct{})
	var once atomic.Bool
	c.SetGitAccessSource(func(ctx context.Context, _ turn.GitAccessInput) (turn.GitAccess, error) {
		if once.Swap(true) {
			return mayRead, nil // the next turn
		}
		close(reached)
		<-ctx.Done()
		return turn.GitAccess{}, ctx.Err()
	})
	<-reached
	at := time.Now()
	if err := c.CancelTurn(ctx, e.th.ID); err != nil {
		t.Fatal(err)
	}
	next := e.waitStarted()
	if took := time.Since(at); took > 8*time.Second {
		t.Errorf("Stop took %s", took)
	}
	got, err := e.store.GetTurn(ctx, tr.ID)
	if err != nil || got.Status != protocol.TurnStatusCancelled || got.ErrorCode != "" {
		t.Errorf("stopped turn: %s %q, %v", got.Status, got.ErrorCode, err)
	}
	if follow, err := e.store.GetTurn(ctx, next); err != nil || follow.UserMessage != "and this" {
		t.Errorf("next turn: %q, %v", follow.UserMessage, err)
	}
}

// heldProject holds up the first look at a project after a turn was stored: the turn has begun, and its Git host
// has not been asked yet.
type heldProject struct {
	*db.DB
	armed            atomic.Bool
	reached, release chan struct{}
}

func (s *heldProject) StartThreadTurn(ctx context.Context, tr protocol.TurnRecord, queued []string, th *protocol.Thread) (protocol.TurnRecord, error) {
	out, err := s.DB.StartThreadTurn(ctx, tr, queued, th)
	s.armed.Store(err == nil)
	return out, err
}

func (s *heldProject) GetProject(ctx context.Context, id string) (protocol.Project, error) {
	if s.armed.Swap(false) {
		close(s.reached)
		<-s.release
	}
	return s.DB.GetProject(ctx, id)
}

// A message sent just before the first question is stored as well: a wait may follow, and a hand-over in it.
func TestAMessageBeforeTheFirstQuestion(t *testing.T) {
	ctx := context.Background()
	e := newGitWaitEnv(t, awayForever)
	c := e.server()
	s := &heldProject{DB: e.store, reached: make(chan struct{}), release: make(chan struct{})}
	c.SetStoreForTest(s)
	tr := e.start(c)
	select {
	case <-s.reached:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn doesn't look at its project")
	}
	if len(e.persons()) != 0 {
		t.Fatal("the Git host was asked already")
	}
	res, err := c.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID})
	close(s.release)
	if err != nil || res.Queued == nil {
		t.Errorf("send = %+v, %v, want it stored", res, err)
	}
	e.waits()
	c.SetCrewWakeForwarder(func(string, string, *protocol.MessageSource) {})
	e.cutWithRetry(c, tr.ID)
	if q, err := e.store.ListThreadQueuedMessages(ctx, e.th.ID); err != nil || len(q) != 1 {
		t.Errorf("stored: %+v, %v", q, err)
	}
}

// The first question can take long too. A message sent meanwhile is stored, not only kept in memory.
func TestAMessageDuringASlowFirstQuestion(t *testing.T) {
	asked, release := make(chan struct{}), make(chan struct{})
	e := newGitWaitEnv(t, func(n int) (turn.GitAccess, error) {
		if n == 1 {
			close(asked)
			<-release
		}
		return mayRead, nil
	})
	c := e.server()
	tr := e.start(c)
	<-asked
	res, err := c.SendOrSteer(context.Background(), e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID})
	close(release)
	if err != nil || res.Queued == nil {
		t.Fatalf("send = %+v, %v, want it stored", res, err)
	}
	if id := e.waitStarted(); id != tr.ID {
		t.Errorf("turn %s started first, want %s", id, tr.ID)
	}
	e.finish <- struct{}{}
	if next, err := e.store.GetTurn(context.Background(), e.waitStarted()); err != nil || next.UserMessage != "and this" {
		t.Errorf("next turn: %q, %v", next.UserMessage, err)
	}
}

// A new server has taken over while the old one still asks for the first time. A message sent to the new one
// is refused by the old one, so the new one stores it: the old one would lose it with the turn.
func TestAMessageToTheNextServerDuringTheWait(t *testing.T) {
	ctx := context.Background()
	asked, release := make(chan struct{}), make(chan struct{})
	e := newGitWaitEnv(t, func(n int) (turn.GitAccess, error) {
		if n == 1 {
			close(asked)
			<-release
		}
		return turn.GitAccess{}, githubAway
	})
	old := e.server()
	tr := e.start(old)
	<-asked
	dir := t.TempDir()
	drain, err := hotreload.StartDrainServer(filepath.Join(dir, "p-4242.sock"), old)
	if err != nil {
		t.Fatal(err)
	}
	defer drain.Close()
	old.SetCrewWakeForwarder(drain.PublishCrewWake)
	peers := hotreload.NewPeerHub(hotreload.PeerHubConfig{Dir: dir})
	defer peers.Close()
	peers.DiscoverAndAttach(ctx)
	next := e.server()
	next.SetPeerProxy(peers)

	res, err := next.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID})
	close(release)
	if err != nil || res.Queued == nil {
		t.Errorf("send = %+v, %v, want it stored", res, err)
	}
	e.cutWithRetry(old, tr.ID)
	if q, err := e.store.ListThreadQueuedMessages(ctx, e.th.ID); err != nil || len(q) != 1 || q[0].Message != "and this" {
		t.Errorf("stored: %+v, %v", q, err)
	}
}

// The server stops, hands over to the next one, or an operator holds new turns: the turn ends at once with
// Retry, no sandbox was asked for, and what was sent meanwhile is still stored.
func TestServerEndsTheWait(t *testing.T) {
	for name, end := range map[string]func(*gitWaitEnv, *turn.Coordinator){
		"stop": func(e *gitWaitEnv, c *turn.Coordinator) { e.stop(c) },
		"hand-over": func(_ *gitWaitEnv, c *turn.Coordinator) {
			c.SetCrewWakeForwarder(func(string, string, *protocol.MessageSource) {})
		},
		"hold": func(e *gitWaitEnv, c *turn.Coordinator) { e.hold(c) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newGitWaitEnv(t, awayForever)
			ctx := context.Background()
			old := e.server()
			tr := e.start(old)
			e.waits()
			if res, err := old.SendOrSteer(ctx, e.th.ID, turn.StartTurnInput{Message: "and this", UserID: db.DefaultUserID}); err != nil || res.Queued == nil {
				t.Fatalf("send = %+v, %v", res, err)
			}
			end(e, old)
			e.cutWithRetry(old, tr.ID)
			e.say(func(int) (turn.GitAccess, error) { return mayRead, nil })
			if _, err := e.store.EndTurnHold(ctx, "test"); err != nil {
				t.Fatal(err)
			}
			if q, err := e.store.ListThreadQueuedMessages(ctx, e.th.ID); err != nil || len(q) != 1 || q[0].StartError != "" {
				t.Errorf("stored: %+v, %v", q, err)
			}
			e.noneStarted()

			next := e.server()
			again, err := next.EditTurn(ctx, e.th.ID, tr.ID, tr.UserMessage, turn.StartTurnInput{UserID: db.DefaultUserID})
			if err != nil {
				t.Fatal(err)
			}
			if id := e.waitStarted(); id != again.ID || e.sandboxes() != 1 {
				t.Errorf("turn %s started, want %s, %d sandboxes", id, again.ID, e.sandboxes())
			}
		})
	}
}

// The host comes back just when this server has begun to hand over: it doesn't ask for a sandbox any more.
func TestNoSandboxOnceTheServerHandsOver(t *testing.T) {
	var c *turn.Coordinator
	e := newGitWaitEnv(t, func(asked int) (turn.GitAccess, error) {
		if asked == 1 {
			return turn.GitAccess{}, githubAway
		}
		c.SetCrewWakeForwarder(func(string, string, *protocol.MessageSource) {})
		return mayRead, nil
	})
	c = e.server()
	e.cutWithRetry(c, e.start(c).ID)
}

func TestGitHostWaitIsShort(t *testing.T) {
	pauses, limited, most := turn.GitWaitTimes()
	if !slices.Equal(pauses, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second}) || limited != time.Minute || most != 5*time.Minute {
		t.Errorf("pauses %v, %s after a limit, %s at most", pauses, limited, most)
	}
}
