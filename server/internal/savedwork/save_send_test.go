package savedwork

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// saver is a sandbox's agent that sends saves. change can spoil an answer.
func saver(t *testing.T, change func(q cloudsync.Request, r *cloudsync.Response) error) (cloudsync.Call, *[]string) {
	t.Helper()
	ep, asked := &cloudsync.Endpoint{SaveWork: PrepareSave}, &[]string{}
	t.Cleanup(ep.CloseAll)
	return func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		*asked = append(*asked, q.Action)
		r, err := ep.Handle(ctx, q, true)
		if err == nil && change != nil {
			err = change(q, &r)
		}
		return r, err
	}, asked
}

func TestTheServerGetsASave(t *testing.T) {
	r := newRepo(t)
	put(t, r.dir, "big.bin", strings.Repeat("0123456789abcdef", 60_000))
	put(t, r.dir, "too-big.bin", strings.Repeat("x", 2<<20))
	call, asked := saver(t, nil)
	var b bytes.Buffer
	limit := Limits{Bytes: 16 << 20, FileBytes: 1 << 20}
	if err := FetchSave(context.Background(), call, r.dir, limit, &b); err != nil {
		t.Fatal(err)
	}
	if p, err := check(t, b.Bytes()); err != nil || len(p.NotSaved) != 1 || p.NotSaved[0] != "too-big.bin" {
		t.Errorf("%+v, %v: the agent has to know the server's limits", p, err)
	}
	if a := *asked; a[len(a)-1] != "close" {
		t.Errorf("the transfer stays open: %q", a)
	}
}

func TestASaveThatDoesNotArriveWhole(t *testing.T) {
	lost, full := errors.New("connection lost"), errors.New("the server's disk is full")
	for name, tc := range map[string]struct {
		change func(q cloudsync.Request, r *cloudsync.Response) error
		out    io.Writer
		limit  Limits
		want   error
	}{
		"another byte": {change: func(_ cloudsync.Request, r *cloudsync.Response) error {
			if len(r.Data) > 0 {
				r.Data = append(bytes.Clone(r.Data[:len(r.Data)-1]), r.Data[len(r.Data)-1]^1)
			}
			return nil
		}, want: errBadSave},
		"another size": {change: func(_ cloudsync.Request, r *cloudsync.Response) error {
			if r.ArchiveSHA256 != "" {
				r.Size++
			}
			return nil
		}, want: errBadSave},
		"the connection is lost": {change: func(q cloudsync.Request, _ *cloudsync.Response) error {
			if q.Action == "read" {
				return lost
			}
			return nil
		}, want: lost},
		"the server can't store it": {out: writerFunc(func([]byte) (int, error) { return 0, full }), want: full},
		"more than a save may have": {limit: Limits{Bytes: 3, FileBytes: 100}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			put(t, dir, "a.txt", "12345")
			call, asked := saver(t, tc.change)
			if tc.out == nil {
				tc.out = io.Discard
			}
			if tc.limit.Bytes == 0 {
				tc.limit = Limits{Bytes: 1 << 20, FileBytes: 1 << 20}
			}
			err := FetchSave(context.Background(), call, dir, tc.limit, tc.out)
			if err == nil || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("%v, want %v", err, tc.want)
			}
			if a := *asked; a[len(a)-1] != "close" {
				t.Errorf("the transfer stays open: %q", a)
			}
		})
	}
	endless := func(_ context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		if q.Action == "read" {
			return cloudsync.Response{Data: make([]byte, 8<<20)}, nil
		}
		return cloudsync.Response{ID: "x"}, nil
	}
	if err := FetchSave(context.Background(), endless, "/workspace", Limits{Bytes: 1 << 20, FileBytes: 1 << 20}, io.Discard); !errors.Is(err, ErrSaveTooLarge) {
		t.Errorf("one that never ends: %v", err)
	}
	call, _ := saver(t, nil)
	if err := FetchSave(context.Background(), call, filepath.Join(t.TempDir(), "gone"), roomy, io.Discard); err == nil {
		t.Error("a missing workspace has a save")
	}
	old := &cloudsync.Endpoint{ListWork: WriteInventory} // v0.2.8-cloud.4
	if err := FetchSave(context.Background(), func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return old.Handle(ctx, q, true)
	}, t.TempDir(), roomy, io.Discard); !errors.Is(err, ErrOldAgent) {
		t.Errorf("an old agent: %v", err)
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }
