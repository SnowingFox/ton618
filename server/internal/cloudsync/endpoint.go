package cloudsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	Folder   = "folder"
	Changes  = "changes"
	Git      = "git"
	GitPatch = "git_patch"
	Work     = "work" // the list of everything in a sandbox's workspace (package savedwork)
	Save     = "save" // the work itself. It is sent while it is made (stream.go)
	// PartSize is the resumable chunk size stored in the server's blob store (16 MB),
	// well under edge 100 MB request limits.
	PartSize = 16 << 20
	// FrameSize is the WebSocket transfer frame payload size (256 KiB raw -> ~342 KiB JSON),
	// keeping heartbeats responsive on slow home uplinks and safely under 1 MiB frame caps.
	FrameSize = 256 << 10
)

// Request is sent by ton618-server to a daemon (device or sandbox) over the authenticated
// /ws/nodes connection. Only opaque per-transfer IDs cross the wire; temp paths never leave
// the node.
type Request struct {
	Action   string `json:"action"` // pack | receive | read | write | finish | close
	ID       string `json:"id,omitempty"`
	Kind     string `json:"kind,omitempty"` // folder | changes | git | git_patch | work | save
	Dir      string `json:"dir,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Default  string `json:"default,omitempty"`
	Base     string `json:"base,omitempty"`
	Full     bool   `json:"full,omitempty"`
	Limits   Limits `json:"limits,omitempty"`
	Offset   int64  `json:"offset,omitempty"`
	Original bool   `json:"original,omitempty"` // secondary stream: base archive for apply(), changes archive for restoreWithChanges(), what left for returnInto()
	Data     []byte `json:"data,omitempty"`
	// Deleted, of a GitReturn: the files that the sandbox says it deleted.
	Deleted []string `json:"deleted,omitempty"`
}

// UnknownKind is the answer of an agent that is older than the kind it is asked for.
const UnknownKind = "unknown archive kind"

// Response is returned by a daemon for one Request.
type Response struct {
	ID            string  `json:"id,omitempty"`
	Kind          string  `json:"kind,omitempty"`
	Full          bool    `json:"full,omitempty"`
	Size          int64   `json:"size,omitempty"`
	ArchiveSHA256 string  `json:"archiveSha256,omitempty"`
	Summary       Summary `json:"summary,omitempty"`
	Applied       Applied `json:"applied,omitempty"`
	Data          []byte  `json:"data,omitempty"`
	// Returned is the end of a GitReturn.
	Returned *Returned `json:"returned,omitempty"`
}

// Call invokes one node-side cloud sync RPC.
type Call func(context.Context, Request) (Response, error)

// Endpoint manages active local pack/receive transfers inside one daemon or embedded node.
type Endpoint struct {
	// ListWork writes the list of the Work kind for the workspace at dir. Without it this agent has no such list.
	ListWork func(ctx context.Context, dir string, w io.Writer) error
	// SaveWork looks at the workspace at dir and returns what writes a save of it. Without it this agent sends no saves.
	SaveWork func(ctx context.Context, dir string, l Limits) (write func(ctx context.Context, w io.Writer) error, err error)

	transfers sync.Map
}

type transfer struct {
	sync.Mutex
	request Request
	path    string
	timer   *time.Timer
	stream  *stream // of a save; it has no file
}

func (t *transfer) file(secondary bool) string {
	if secondary {
		return filepath.Join(t.path, "secondary")
	}
	return filepath.Join(t.path, "archive")
}

func rootDir(path string) (string, error) {
	home, _ := os.UserHomeDir()
	if strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[2:])
	}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) == path || (home != "" && path == home) || strings.ContainsAny(path, "\x00\r\n") {
		return "", errors.New("select a specific absolute project folder")
	}
	st, err := os.Lstat(path)
	if err == nil && (!st.IsDir() || st.Mode()&os.ModeSymlink != 0) {
		return "", errors.New("select a real folder, not a symlink")
	}
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return path, nil
}

// Handle serves one cloud sync request. sandbox must reflect the node's own trusted startup
// identity (ton618-daemon sandbox vs paired device) and never come from the request payload.
func (ep *Endpoint) Handle(ctx context.Context, q Request, sandbox bool) (Response, error) {
	var out Response
	if q.Action == "pack" || q.Action == "receive" {
		if q.Kind != Folder && q.Kind != Changes && q.Kind != Git && q.Kind != GitPatch && q.Kind != GitReturn && (q.Kind != Work || ep.ListWork == nil) && (q.Kind != Save || ep.SaveWork == nil) {
			return out, errors.New(UnknownKind)
		}
		if (q.Kind == Work || q.Kind == Save) && (!sandbox || q.Action != "pack") { // what is on a person's device stays there
			return out, errors.New("handoff direction not allowed")
		}
		// Enforce direction invariants:
		// - A device may pack(Folder), pack(Git), receive(Changes) or receive(GitReturn). It NEVER runs receive(Git) or receive(Folder).
		// - A sandbox may pack(Changes), pack(Git), pack(GitPatch), receive(Folder), or receive(Git). It NEVER runs pack(Folder), receive(Changes) or receive(GitReturn).
		if q.Action == "pack" && ((sandbox && q.Kind == Folder) || (!sandbox && (q.Kind == Changes || q.Kind == GitPatch)) || q.Kind == GitReturn) {
			return out, errors.New("handoff direction not allowed")
		}
		if q.Action == "receive" && (q.Kind == GitPatch || (!sandbox && q.Kind != Changes && q.Kind != GitReturn) || (sandbox && (q.Kind == Changes || q.Kind == GitReturn))) {
			return out, errors.New("handoff direction not allowed")
		}
		dir, err := rootDir(q.Dir)
		if err != nil {
			return out, err
		}
		if q.Kind == Save {
			return ep.startStream(ctx, dir, q)
		}
		q.Limits = q.Limits.Normalized()
		q.Dir = dir
		tmp, err := os.MkdirTemp("", "cloud-sync-")
		if err != nil {
			return out, err
		}
		t := &transfer{request: q, path: tmp}
		out.ID = uuid.NewString()
		if q.Action == "pack" {
			out.Kind, out.Full = q.Kind, q.Full
			if q.Kind == Work {
				err = ep.listWork(ctx, q.Dir, t.file(false))
			} else {
				err = t.pack(ctx, q, &out.Summary)
			}
			if err != nil {
				_ = os.RemoveAll(tmp)
				if out.Summary.Over != "" {
					out.ID = ""
					return out, nil
				}
				return out, err
			}
			if out.Summary.Empty && (q.Kind == Git || q.Kind == GitPatch) {
				_ = os.RemoveAll(tmp)
				out.ID = ""
				return out, nil
			}
			st, x := os.Stat(t.file(false))
			if x != nil || st.Size() > q.Limits.WireLimit() {
				_ = os.RemoveAll(tmp)
				return out, errors.New("archive exceeds transfer limit")
			}
			sha, x := fileSHA256(t.file(false))
			if x != nil {
				_ = os.RemoveAll(tmp)
				return out, x
			}
			out.Size = st.Size()
			out.ArchiveSHA256 = sha
		}
		id := out.ID
		t.timer = time.AfterFunc(15*time.Minute, func() { ep.close(id) })
		ep.transfers.Store(id, t)
		return out, nil
	}
	if q.Action == "close" {
		ep.close(q.ID)
		return out, nil
	}
	v, ok := ep.transfers.Load(q.ID)
	if !ok {
		return out, errors.New("transfer expired")
	}
	t := v.(*transfer)
	t.Lock()
	defer t.Unlock()
	t.timer.Reset(15 * time.Minute)
	if t.stream != nil {
		if q.Action != "read" {
			return out, errors.New("invalid transfer action")
		}
		return t.stream.read(ctx, q.Offset)
	}
	path := t.file(q.Original)
	req := t.request
	switch {
	case q.Action == "read" && req.Action == "pack" && q.Offset >= 0:
		f, err := os.Open(path)
		if err != nil {
			return out, err
		}
		defer f.Close()
		b := make([]byte, FrameSize)
		n, err := f.ReadAt(b, q.Offset)
		if err == io.EOF {
			err = nil
		}
		out.Data = b[:n]
		return out, err
	case q.Action == "write" && req.Action == "receive" && len(q.Data) <= FrameSize && q.Offset >= 0 && q.Offset+int64(len(q.Data)) <= req.Limits.WireLimit():
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return out, err
		}
		_, err = f.WriteAt(q.Data, q.Offset)
		return out, errors.Join(err, f.Close())
	case q.Action == "finish" && req.Action == "receive":
		req.Action = "finished"
		t.request = req
		if req.Kind == Git {
			return out, overlay(ctx, req.Dir, t.file(false), req)
		}
		if req.Kind == GitReturn {
			end := returnInto(ctx, req.Dir, t.file(false), t.file(true), req)
			out.Returned = &end
			return out, nil
		}
		in, err := os.Open(t.file(false))
		if err != nil {
			return out, err
		}
		defer in.Close()
		if req.Kind == Folder {
			// Optional secondary stream holds the thread's latest change set to replay atop the baseline.
			var changesIn io.Reader
			if sec, serr := os.Open(t.file(true)); serr == nil {
				defer sec.Close()
				changesIn = sec
			}
			return out, restoreWithChanges(ctx, req.Dir, in, changesIn, req.Limits)
		}
		orig, err := os.Open(t.file(true))
		if err != nil {
			return out, err
		}
		defer orig.Close()
		out.Applied, err = apply(ctx, req.Dir, in, orig, req.Limits)
		return out, err
	}
	return out, errors.New("invalid transfer action")
}

func (ep *Endpoint) listWork(ctx context.Context, dir, file string) error {
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	return errors.Join(ep.ListWork(ctx, dir, f), f.Close())
}

// CloseAll removes every active transfer temp directory (called on daemon disconnect/shutdown).
func (ep *Endpoint) CloseAll() {
	ep.transfers.Range(func(k, _ any) bool {
		if id, ok := k.(string); ok {
			ep.close(id)
		}
		return true
	})
}

func (t *transfer) pack(ctx context.Context, q Request, s *Summary) error {
	if q.Kind == Git || q.Kind == GitPatch {
		return bundle(ctx, q.Dir, t.file(false), q, s)
	}
	var base manifest
	var err error
	if q.Kind == Changes {
		base, err = baseline(q.Dir)
		if err != nil {
			return fmt.Errorf("cloud baseline missing: %w", err)
		}
	}
	f, err := os.Create(t.file(false))
	if err != nil {
		return err
	}
	defer f.Close()
	s.names = q.Kind == Changes // names of files on a device stay there
	return pack(ctx, q.Dir, base, q.Limits, s, f)
}

func (ep *Endpoint) close(id string) {
	if v, ok := ep.transfers.LoadAndDelete(id); ok {
		t := v.(*transfer)
		if t.stream != nil {
			t.stream.stop() // before the lock: a read may wait for bytes
		}
		t.Lock()
		defer t.Unlock()
		if t.timer != nil {
			t.timer.Stop()
		}
		if t.path != "" {
			_ = os.RemoveAll(t.path)
		}
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
