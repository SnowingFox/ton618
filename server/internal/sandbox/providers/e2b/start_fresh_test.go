package e2b_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
)

var _ sandbox.FreshStarter = (*e2b.Driver)(nil)

// Only a pause without memory ends the programs. With memory they would go on, so there is no fresh start (TON-362).
func TestE2BStartFresh(t *testing.T) {
	for name, tc := range map[string]struct {
		fsOnly bool
		want   error
	}{"paused without memory": {true, nil}, "paused with memory": {false, sandbox.ErrUnsupported}} {
		t.Run(name, func(t *testing.T) {
			srv := e2btest.New(e2btest.Options{APIKey: "k", FSOnly: tc.fsOnly})
			defer srv.Close()
			ctx, meta, d := context.Background(), sandbox.CallMeta{RequestID: "req_x"}, newDriver(t, srv, "auto")
			c, _, _, err := d.Create(ctx, meta, sandbox.CreateSpec{Key: "k1", Timeout: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := d.StartFresh(ctx, meta, c.Ref, time.Minute); !errors.Is(err, sandbox.ErrConflict) {
				t.Errorf("on a running one: %v", err)
			}
			if _, _, err := d.Pause(ctx, meta, c.Ref); err != nil {
				t.Fatal(err)
			}
			conn, _, _, err := d.StartFresh(ctx, meta, c.Ref, time.Minute)
			if tc.want == nil && (err != nil || conn.Ref != c.Ref) || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("%+v %v, want %v", conn, err, tc.want)
			}
			want := sandbox.ProviderRunning
			if tc.want != nil {
				want = sandbox.ProviderPaused // it must not wake up as it was
			}
			if info, err := d.Info(ctx, meta, c.Ref); err != nil || info.State != want {
				t.Errorf("afterwards: %+v %v, want %s", info, err, want)
			}
			if _, err := d.Kill(ctx, meta, permitOn(c.Ref)); err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := d.StartFresh(ctx, meta, c.Ref, time.Minute); !errors.Is(err, sandbox.ErrNotFound) {
				t.Errorf("on one that is gone: %v", err)
			}
		})
	}
}
