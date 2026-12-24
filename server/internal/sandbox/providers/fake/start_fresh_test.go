package fake

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

var _ sandbox.FreshStarter = (*Driver)(nil)

func TestStartFresh(t *testing.T) {
	ctx, d := context.Background(), New(Options{Root: t.TempDir(), Record: true, MemoryPause: true})
	defer d.Close()
	c, _, _, err := d.Create(ctx, sandbox.CallMeta{}, sandbox.CreateSpec{Key: "k", Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.StartFresh(ctx, sandbox.CallMeta{}, c.Ref, time.Minute); !errors.Is(err, sandbox.ErrConflict) {
		t.Errorf("on a running one: %v", err)
	}
	if _, _, err := d.Pause(ctx, sandbox.CallMeta{}, c.Ref); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.StartFresh(ctx, sandbox.CallMeta{}, c.Ref, time.Minute); err != nil || d.State(c.Ref) != sandbox.ProviderRunning {
		t.Errorf("%v, %s", err, d.State(c.Ref))
	}
	if _, _, _, err := d.StartFresh(ctx, sandbox.CallMeta{}, "gone", time.Minute); !errors.Is(err, sandbox.ErrNotFound) {
		t.Errorf("on one that is gone: %v", err)
	}
}
