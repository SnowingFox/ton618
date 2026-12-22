package turn_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type failingVariableStore struct {
	*cloudStore
	fail atomic.Int32
}

func (s *failingVariableStore) GetEnvironmentByProject(context.Context, string) (machines.Environment, error) {
	if s.fail.Add(-1) >= 0 {
		return machines.Environment{}, errors.New("raw storage error")
	}
	return machines.Environment{Spec: machines.EnvironmentSpec{EnvVars: map[string]string{"APP_STAGE": "integration"}}}, nil
}

// In Cloud too, a turn whose project variables can't be read ends before a sandbox starts.
func TestCloudTurnStopsWhenVariablesCannotBeRead(t *testing.T) {
	defer turn.SetProjectVariablePausesForTest(time.Millisecond)()
	ctx := context.Background()
	e := newCloudTurnEnv(t, bareRemote(t), nil)
	store := &failingVariableStore{cloudStore: e.cs}
	e.coord.SetStoreForTest(store)
	run := func() protocol.TurnRecord {
		rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
			t.Fatal(err)
		}
		return e.f.store.turns[rec.ID]
	}
	store.fail.Store(3)
	if got := run(); len(*e.reqs) != 0 || got.Status != protocol.TurnStatusFailed || got.ErrorMessage != "Couldn't read the project's variables. Try again" {
		t.Fatalf("agent starts = %d, turn = %s %q", len(*e.reqs), got.Status, got.ErrorMessage)
	}
	var sandboxes int
	if err := e.pg.Pool().QueryRow(ctx, `SELECT count(*) FROM cloud_sandboxes WHERE thread_id = 'th-cloud' AND workspace_id = $1`, e.f.store.threads["th-cloud"].WorkspaceID).Scan(&sandboxes); err != nil || sandboxes != 0 {
		t.Fatalf("sandboxes = %d %v, want none started", sandboxes, err)
	}
	store.fail.Store(0)
	if got := run(); len(*e.reqs) != 1 || got.Status != protocol.TurnStatusCompleted {
		t.Fatalf("agent starts = %d, turn = %s %q", len(*e.reqs), got.Status, got.ErrorMessage)
	}
	step := ""
	for _, s := range e.lastCheckout().Steps {
		if s.ID == protocol.CheckoutStepEnvInject {
			step = s.Status + " " + s.Detail
		}
	}
	if step != "completed 1 variables" {
		t.Fatalf("env step = %q", step)
	}
}
