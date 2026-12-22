package turn

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// accessBook answers for each person, the way the API server does.
type accessBook struct {
	byPerson map[string]GitAccess
	down     bool
	asked    []string
}

func (b *accessBook) source(_ context.Context, in GitAccessInput) (GitAccess, error) {
	b.asked = append(b.asked, in.PersonID)
	if b.down {
		return GitAccess{}, errors.New("host unreachable")
	}
	return b.byPerson[in.PersonID], nil
}

func hasToConnect(name string) GitAccess {
	return GitAccess{Message: name + " has to connect GitHub", Fix: protocol.CheckoutFixConnectGitHub}
}

// sharedDevice is a device ada and bob both use, with a project whose repository only ada reaches.
func sharedDevice(t *testing.T) (*checkoutTestStore, *gatedTarget, *reqRunner, *Coordinator, *accessBook) {
	t.Helper()
	store, gt, _, _ := setupDeviceThread(t, newRemoteRepo(t))
	close(gt.gate)
	for _, id := range []string{"ada", "bob"} {
		store.threads["th-"+id] = protocol.Thread{ID: "th-" + id, WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Title: id,
			Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CreatedByUserID: id}
	}
	run := &reqRunner{}
	reg := harness.NewRegistry(nil)
	reg.Register(run)
	c := NewCoordinator(store, testNodes{rt: testNodeRuntime{tgt: gt}}, reg, nil, nil)
	book := &accessBook{byPerson: map[string]GitAccess{"ada": {Usable: true}, "bob": hasToConnect("Bob")}}
	c.SetGitAccessSource(book.source)
	return store, gt, run, c, book
}

func (r *reqRunner) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.reqs)
}

func say(t *testing.T, c *Coordinator, store *checkoutTestStore, threadID, sender string, src *protocol.MessageSource) protocol.TurnRecord {
	t.Helper()
	rec, err := c.StartTurn(context.Background(), threadID, StartTurnInput{Message: "go", UserID: sender, Source: src})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.WaitThreadIdle(context.Background(), threadID); err != nil {
		t.Fatal(err)
	}
	got, err := store.GetTurn(context.Background(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// A checkout one member made on a shared device never serves a member without access: their turn
// stops before anything runs there, says who has to do what, and works once they did it.
func TestTurnStopsBeforeItStartsWithoutAccess(t *testing.T) {
	store, gt, run, c, book := sharedDevice(t)
	if got := say(t, c, store, "th-ada", "ada", nil); got.Status == protocol.TurnStatusFailed || run.count() != 1 {
		t.Fatalf("ada's turn: %+v", got)
	}
	before := len(gt.calls)
	got := say(t, c, store, "th-bob", "bob", nil)
	if got.Status != protocol.TurnStatusFailed || got.ErrorCode != ErrorCodeCheckoutFailed || got.ErrorMessage != "Bob has to connect GitHub" {
		t.Errorf("bob's turn = %s %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
	}
	if run.count() != 1 || len(gt.calls) != before {
		t.Errorf("bob's turn ran something: %d harness starts, %d new commands", run.count()-1, len(gt.calls)-before)
	}
	th, _ := store.GetThread(context.Background(), "th-bob")
	if st := th.CheckoutStatus; st == nil || st.Phase != protocol.CheckoutPhaseError || st.Fix != protocol.CheckoutFixConnectGitHub || st.Error != got.ErrorMessage {
		t.Errorf("the thread shows %+v", st)
	}
	// bob connects and presses Retry.
	book.byPerson["bob"] = GitAccess{Usable: true}
	if _, err := c.RetryCheckout(context.Background(), "th-bob", StartTurnInput{UserID: "bob"}); err != nil {
		t.Fatal(err)
	}
	_ = c.WaitThreadIdle(context.Background(), "th-bob")
	if run.count() != 2 {
		t.Error("the turn doesn't go on after the fix")
	}
}

func TestTurnStopsWhenAccessCannotBeChecked(t *testing.T) {
	store, _, run, c, book := sharedDevice(t)
	book.down = true
	got := say(t, c, store, "th-ada", "ada", nil)
	th, _ := store.GetThread(context.Background(), "th-ada")
	if got.Status != protocol.TurnStatusFailed || run.count() != 0 || !strings.Contains(got.ErrorMessage, "Try again") || th.CheckoutStatus.Fix != protocol.CheckoutFixRetry {
		t.Errorf("turn = %s %q", got.Status, got.ErrorMessage)
	}
}

func TestOwnComputerRunsWithoutAConnection(t *testing.T) {
	store, _, run, c, book := sharedDevice(t)
	book.byPerson["bob"] = GitAccess{OwnComputer: true}
	if got := say(t, c, store, "th-bob", "bob", nil); got.Status == protocol.TurnStatusFailed || run.count() != 1 {
		t.Errorf("turn = %s %q", got.Status, got.ErrorMessage)
	}
}

// Unattended work uses its owner's account, and names the owner when that account is gone.
func TestUnattendedTurnsUseTheirOwnersAccount(t *testing.T) {
	store, _, run, c, book := sharedDevice(t)
	automation := &protocol.MessageSource{Kind: protocol.MessageSourceAutomation}
	if got := say(t, c, store, "th-ada", "bob", automation); got.ErrorMessage != "Bob has to connect GitHub" {
		t.Errorf("an automation that runs as bob on ada's thread: %q", got.ErrorMessage)
	}
	say(t, c, store, "th-ada", "", &protocol.MessageSource{Kind: protocol.MessageSourceTimer})
	if run.count() != 1 {
		t.Error("ada's timer must run with ada's access")
	}
	if !slices.Contains(book.asked, "bob") || slices.Contains(book.asked, "") {
		t.Errorf("asked for %v", book.asked)
	}
	book.byPerson["ada"] = hasToConnect("Ada")
	if got := say(t, c, store, "th-ada", "", &protocol.MessageSource{Kind: protocol.MessageSourceTimer}); got.Status != protocol.TurnStatusFailed || got.ErrorMessage != "Ada has to connect GitHub" {
		t.Errorf("after ada disconnected: %s %q", got.Status, got.ErrorMessage)
	}
}

// A captain answers with its owner's access whoever writes, and without its checkout when the
// owner has none.
func TestCaptainUsesItsOwnersAccess(t *testing.T) {
	store, gt, run, c, book := sharedDevice(t)
	store.threads["cap"] = protocol.Thread{ID: "cap", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Title: "cap", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, IsCaptain: true, CreatedByUserID: "ada", Cwd: gt.home, BotHome: gt.home}
	say(t, c, store, "cap", "bob", nil)
	if run.count() != 1 || run.last(t).ExtraEnv["TON618_PROJECT_DIR"] == "" {
		t.Error("ada's captain must use ada's access when bob writes")
	}
	book.byPerson["ada"] = hasToConnect("Ada")
	say(t, c, store, "cap", "bob", nil)
	th, _ := store.GetThread(context.Background(), "cap")
	if run.count() != 2 || run.last(t).ExtraEnv["TON618_PROJECT_DIR"] != "" {
		t.Error("without ada's access the captain must answer without the checkout")
	}
	if st := th.CheckoutStatus; st == nil || !st.Continued || st.Error != "Ada has to connect GitHub" {
		t.Errorf("the captain shows %+v", st)
	}
	if got := say(t, c, store, "cap", "bob", &protocol.MessageSource{Kind: protocol.MessageSourceAutomation}); got.ErrorMessage != "Bob has to connect GitHub" {
		t.Errorf("bob's automation on ada's captain: %q", got.ErrorMessage)
	}
}

// In a workstream the writer's access counts, and a writer without it is told so.
func TestWorkstreamUsesTheWritersAccess(t *testing.T) {
	store, gt, run, c, _ := sharedDevice(t)
	store.threads["stream"] = protocol.Thread{ID: "stream", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Title: "s", Harness: protocol.HarnessClaudeCode,
		Status: protocol.ThreadStatusIdle, IsCaptain: true, CaptainKind: protocol.CaptainKindWorkstream, CreatedByUserID: "ada", EditorUserIDs: []string{"bob"},
		Cwd: gt.home, BotHome: gt.home}
	if got := say(t, c, store, "stream", "bob", nil); got.ErrorMessage != "Bob has to connect GitHub" || run.count() != 0 {
		t.Errorf("bob's message: %s %q", got.Status, got.ErrorMessage)
	}
	if got := say(t, c, store, "stream", "ada", nil); got.Status == protocol.TurnStatusFailed || run.count() != 1 {
		t.Errorf("ada's message: %s %q", got.Status, got.ErrorMessage)
	}
}
