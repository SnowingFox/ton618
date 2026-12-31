package turn

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"log"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// The disk of a cloud sandbox ends with it, and the agent's session with the disk. So after each turn there a sealed copy of the
// session's file is kept with the server's other files, and the next sandbox gets it back (TON-635). A person's computer keeps its
// own files: nothing is copied from there.

// SessionSealer seals the copies (satisfied by *grants.SecretBox).
type SessionSealer interface {
	Seal(plaintext, aad []byte) ([]byte, error)
	Open(sealed, aad []byte) ([]byte, error)
}

const (
	sessionCopyTimeout = 20 * time.Second
	// maxSessionCopy bounds what goes over the network at the end of each turn, which waits for it. A longer session has no copy:
	// in a new sandbox its agent gets the conversation from the log.
	maxSessionCopy = 32 << 20
)

// SetSessionSealer turns the copies on.
func (c *Coordinator) SetSessionSealer(s SessionSealer) {
	c.cfgMu.Lock()
	c.sessionSealer = s
	c.cfgMu.Unlock()
}

func (c *Coordinator) sessionCopies() (SessionSealer, blobstore.Store, agentSessionStore, bool) {
	c.cfgMu.RLock()
	sealer, blobs := c.sessionSealer, c.blobs
	c.cfgMu.RUnlock()
	st, ok := c.store.(agentSessionStore)
	return sealer, blobs, st, ok && sealer != nil && blobs != nil
}

// copyOf binds a copy to the thread, the session and the last turn in it: an older copy, or that of another session, doesn't open.
func copyOf(threadID string, s db.AgentSession) []byte {
	return []byte(strings.Join([]string{"session", threadID, string(s.Harness), s.SessionID, s.LastTurnID}, "\x00"))
}

// copySession keeps the session as it is after turnID, while the turn still holds its sandbox.
func (c *Coordinator) copySession(cl *cloudLaunch, thread protocol.Thread, turnID string) {
	sealer, blobs, st, ok := c.sessionCopies()
	if !ok || cl == nil || cl.exec == nil || !harness.SessionMoveSupported(thread.Harness) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionCopyTimeout)
	defer cancel()
	s, err := st.AgentSession(ctx, thread.ID, thread.Harness)
	if err != nil || s == nil || s.LastTurnID != turnID {
		return // the agent didn't get that far
	}
	keep := func() error {
		file, err := harness.ReadSessionFile(ctx, cl.exec, s.SessionOrigin, maxSessionCopy)
		if err != nil {
			return err
		}
		var packed bytes.Buffer
		zip, _ := gzip.NewWriterLevel(&packed, gzip.BestSpeed)
		if _, err := zip.Write(harness.PackSession(file)); err != nil {
			return err
		}
		if err := zip.Close(); err != nil {
			return err
		}
		sealed, err := sealer.Seal(packed.Bytes(), copyOf(thread.ID, *s))
		if err != nil {
			return err
		}
		key := "agent-sessions/" + thread.ID + "/" + string(thread.Harness)
		if err := st.SessionCopied(ctx, thread.ID, thread.Harness, key); err != nil { // first: with it the file goes when the thread does
			return err
		}
		if _, err := blobs.Put(ctx, key, bytes.NewReader(sealed), blobstore.WithContentLength(int64(len(sealed)))); err != nil {
			return err
		}
		// Deleted meanwhile, the thread has taken only what was there by then.
		if err := st.SessionCopied(ctx, thread.ID, thread.Harness, key); errors.Is(err, db.ErrNotFound) {
			return errors.Join(err, blobs.Delete(ctx, key))
		}
		return nil
	}
	if err := keep(); err != nil {
		log.Printf("thread %s: no copy of its agent's session: %s", thread.ID, errkind.Of(err))
	}
}

// restoreCopy puts the copy of s where the agent looks for it when it works in req's folder on execTarget.
func (c *Coordinator) restoreCopy(ctx context.Context, thread protocol.Thread, s db.AgentSession, execTarget target.ExecutionTarget, req harness.TurnRequest) bool {
	sealer, blobs, _, ok := c.sessionCopies()
	if !ok || s.CopyKey == "" || !harness.SessionMoveSupported(thread.Harness) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, sessionCopyTimeout)
	defer cancel()
	restore := func() error {
		in, err := blobs.Get(ctx, s.CopyKey)
		if err != nil {
			return err
		}
		defer in.Close()
		sealed, err := io.ReadAll(io.LimitReader(in, harness.MaxSessionFileBytes+1<<20))
		if err != nil {
			return err
		}
		packed, err := sealer.Open(sealed, copyOf(thread.ID, s))
		if err != nil {
			return err
		}
		zip, err := gzip.NewReader(bytes.NewReader(packed))
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(io.LimitReader(zip, harness.MaxSessionFileBytes+1<<20))
		if err != nil {
			return err
		}
		file := &harness.SessionFile{Harness: thread.Harness, ID: s.SessionID}
		if err := harness.UnpackSession(file, raw); err != nil {
			return err
		}
		return harness.WriteSessionFile(ctx, execTarget, file, req.Cwd, harnessConfigDir(thread.Harness, req.ExtraEnv))
	}
	if err := restore(); err != nil {
		log.Printf("thread %s: the copy of its agent's session can't be used: %s", thread.ID, errkind.Of(err))
		return false
	}
	return true
}

// restoreOnNewDisk brings the session back that the turn is about to resume, when its sandbox has a new disk. Without a copy the
// agent doesn't find it, and gets the conversation from the log.
func (c *Coordinator) restoreOnNewDisk(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, m *managedTurn) {
	_, _, st, ok := c.sessionCopies()
	if !ok || !m.newDisk {
		return
	}
	if s, err := st.AgentSession(ctx, thread.ID, thread.Harness); err == nil && s != nil && s.SessionID == strings.TrimSpace(thread.HarnessSessionID) {
		c.restoreCopy(ctx, thread, *s, execTarget, req)
	}
}
