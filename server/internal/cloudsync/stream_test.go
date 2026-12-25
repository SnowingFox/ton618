package cloudsync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type writeSave = func(ctx context.Context, w io.Writer) error

// openSave starts a save that write makes, and returns how to ask for more of it.
func openSave(t *testing.T, write writeSave) (ep *Endpoint, id string, read func(offset int64) (Response, error)) {
	t.Helper()
	ep = &Endpoint{SaveWork: func(context.Context, string, Limits) (func(context.Context, io.Writer) error, error) {
		return write, nil
	}}
	t.Cleanup(ep.CloseAll)
	r, err := ep.Handle(context.Background(), Request{Action: "pack", Kind: Save, Dir: t.TempDir()}, true)
	if err != nil || r.ID == "" {
		t.Fatalf("%+v, %v", r, err)
	}
	return ep, r.ID, func(offset int64) (Response, error) {
		return ep.Handle(context.Background(), Request{Action: "read", ID: r.ID, Offset: offset}, true)
	}
}

func TestASaveIsSentWhileItIsMade(t *testing.T) {
	want := bytes.Repeat([]byte("0123456789"), 100_000) // some frames, the last one not full
	_, _, read := openSave(t, func(_ context.Context, w io.Writer) error {
		for i := 0; i < len(want); i += 70_000 {
			if _, err := w.Write(want[i:min(i+70_000, len(want))]); err != nil {
				return err
			}
		}
		return nil
	})
	var got []byte
	for {
		r, err := read(int64(len(got)))
		if err != nil {
			t.Fatal(err)
		}
		again, err := read(int64(len(got))) // the answer got lost
		if err != nil || !bytes.Equal(again.Data, r.Data) || again.ArchiveSHA256 != r.ArchiveSHA256 {
			t.Fatalf("the second answer for %d differs: %v", len(got), err)
		}
		if r.ArchiveSHA256 != "" {
			sum := sha256.Sum256(want)
			if r.Size != int64(len(want)) || r.ArchiveSHA256 != hex.EncodeToString(sum[:]) || !bytes.Equal(got, want) {
				t.Errorf("%d bytes, said %d", len(got), r.Size)
			}
			return
		}
		got = append(got, r.Data...)
		if _, err := read(int64(len(got)) + 1); err == nil {
			t.Fatal("bytes were left out")
		}
	}
}

func TestASaveThatIsNotReadToItsEnd(t *testing.T) {
	was := streamPatience
	streamPatience = 20 * time.Millisecond
	t.Cleanup(func() { streamPatience = was })

	broken := errors.New("a file changed")
	_, _, read := openSave(t, func(_ context.Context, w io.Writer) error { _, _ = w.Write([]byte("half")); return broken })
	if r, err := read(0); !errors.Is(err, broken) {
		t.Errorf("half a save: %+v, %v", r, err)
	}

	ended := make(chan error, 1)
	ep, id, read := openSave(t, func(ctx context.Context, _ io.Writer) error { <-ctx.Done(); ended <- ctx.Err(); return ctx.Err() })
	if r, err := read(0); err != nil || len(r.Data) != 0 || r.ArchiveSHA256 != "" {
		t.Errorf("nothing yet: %+v, %v", r, err)
	}
	if _, err := ep.Handle(context.Background(), Request{Action: "finish", ID: id}, true); err == nil {
		t.Error("a save can be finished by the server")
	}
	if _, err := ep.Handle(context.Background(), Request{Action: "close", ID: id}, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("it goes on after the close")
	}

	full := make(chan error, 1) // nobody reads: it must not go on for ever, or fill the memory
	ep, id, _ = openSave(t, func(_ context.Context, w io.Writer) error {
		var err error
		for err == nil {
			_, err = w.Write(make([]byte, FrameSize))
		}
		full <- err
		return err
	})
	select {
	case <-full:
		t.Error("it wrote without a reader")
	case <-time.After(50 * time.Millisecond):
	}
	_, _ = ep.Handle(context.Background(), Request{Action: "close", ID: id}, true)
	if err := <-full; !errors.Is(err, context.Canceled) {
		t.Errorf("closed: %v", err)
	}
}

func TestWhoSendsNoSave(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ask := func(ep *Endpoint, action string, sandbox bool) error {
		_, err := ep.Handle(context.Background(), Request{Action: action, Kind: Save, Dir: dir}, sandbox)
		return err
	}
	if err := ask(&Endpoint{}, "pack", true); err == nil || err.Error() != UnknownKind {
		t.Errorf("an agent from before saves: %v", err)
	}
	ep := &Endpoint{SaveWork: func(context.Context, string, Limits) (func(context.Context, io.Writer) error, error) {
		t.Error("it looked at the files")
		return nil, errors.New("no")
	}}
	if ask(ep, "pack", false) == nil {
		t.Error("a person's device sends a save")
	}
	if ask(ep, "receive", true) == nil {
		t.Error("a sandbox takes a save this way")
	}
}
