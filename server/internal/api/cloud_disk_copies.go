package api

import (
	"context"
	"io"
	"log"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Checked copies of a sandbox's /workspace (TON-362). One has the work of every thread that ever worked on the disk (TON-430),
// so only somebody who can open all of them learns about it or gets it.

// DiskCopies is where the files of the copies are (savestore.Keeper).
type DiskCopies interface {
	Has(s db.CloudSave) bool
	WriteZip(ctx context.Context, s db.CloudSave, w io.Writer) error
}

// SetDiskCopies wires them (nil = this server keeps none).
func (s *Server) SetDiskCopies(c DiskCopies) { s.diskCopies = c }

// readsCopy returns the threads whose work is in a copy, when p can open every one of them now. The threads of somebody's own
// project are private (migration 091).
func (s *Server) readsCopy(ctx context.Context, p auth.Principal, row db.CloudSandboxRow, c db.CloudSave) ([]protocol.CloudThreadRef, bool, error) {
	if len(c.Threads) == 0 || p.Kind == auth.PrincipalTurn || p.Kind == auth.PrincipalAnonymous || !s.maySeeOnly(p, row.ProjectOnlyUserID) {
		return nil, false, nil
	}
	threads, err := s.db.ListThreadsByIDs(ctx, c.Threads)
	if err != nil || len(threads) != len(c.Threads) {
		return nil, false, err
	}
	var out []protocol.CloudThreadRef
	for _, th := range threads {
		if !s.canAccessThread(p, th) {
			return nil, false, nil
		}
		out = append(out, protocol.CloudThreadRef{ID: th.ID, Code: th.Code, Title: th.Title})
	}
	slices.SortFunc(out, func(a, b protocol.CloudThreadRef) int { return strings.Compare(a.Code, b.Code) })
	return out, true, nil
}

const maxCopyNames = protocol.MaxCloudFileNames

// copyViews are the copies of the disk of row that p may read, and whose files are there.
func (s *Server) copyViews(ctx context.Context, p auth.Principal, row db.CloudSandboxRow) []protocol.CloudDiskCopy {
	if s.diskCopies == nil {
		return nil
	}
	all, err := s.db.CloudSaves(ctx, row.ID)
	if err != nil {
		log.Printf("cloud: sandbox=%s: its copies: %s", row.ID, errkind.Of(err))
		return nil
	}
	var out []protocol.CloudDiskCopy
	for _, c := range all {
		threads, ok, err := s.readsCopy(ctx, p, row, c)
		if err != nil || !ok || c.CheckedAt == nil || !s.diskCopies.Has(c) {
			continue
		}
		v := protocol.CloudDiskCopy{ID: c.ID, At: c.CheckedAt.UTC().Format(time.RFC3339), Bytes: c.Bytes, Complete: c.Complete, Threads: threads,
			NotSaved: c.Report.NotSaved[:min(len(c.Report.NotSaved), maxCopyNames)], NotSavedN: len(c.Report.NotSaved),
			Emptied: c.Report.Emptied[:min(len(c.Report.Emptied), maxCopyNames)], EmptiedN: len(c.Report.Emptied),
			Doubts: c.Report.Doubts[:min(len(c.Report.Doubts), maxCopyNames)], Installed: c.Report.Installed[:min(len(c.Report.Installed), maxCopyNames)]}
		if !s.ownsSandbox(p, row.OwnerUserID) {
			v.NotSaved, v.NotSavedN, v.Emptied, v.EmptiedN, v.Doubts = nil, 0, nil, 0, nil
		}
		if c.KeptUntil != nil {
			v.KeptUntil = c.KeptUntil.UTC().Format(time.RFC3339)
		}
		out = append(out, v)
	}
	return out
}

// copyWait is how long a download waits for another one, and copyStall how long for a reader that takes nothing.
const (
	copyWait  = 15 * time.Second
	copyStall = time.Minute
)

// GET /api/cloud/sandboxes/{id}/copies/{copyId}/download: a copy as a ZIP file. Never for a turn token.
func (s *Server) handleDownloadDiskCopy(w http.ResponseWriter, r *http.Request) {
	missing := func() { writeError(w, http.StatusNotFound, "not_found", "copy not found") }
	if s.cloudFor(r.Context()) == nil || s.diskCopies == nil {
		missing()
		return
	}
	row, err := s.db.GetCloudSandbox(r.Context(), strings.TrimSpace(chi.URLParam(r, "id")))
	if err != nil {
		missing()
		return
	}
	p, member, err := s.inWorkspaceOf(r.Context(), auth.FromContext(r.Context()), row)
	if err != nil {
		handleDBError(w, err, "copy not found")
		return
	}
	if !member {
		missing()
		return
	}
	all, err := s.db.CloudSaves(r.Context(), row.ID)
	if err != nil {
		handleDBError(w, err, "copy not found")
		return
	}
	i := slices.IndexFunc(all, func(x db.CloudSave) bool { return x.ID == chi.URLParam(r, "copyId") })
	if i < 0 {
		missing()
		return
	}
	threads, ok, err := s.readsCopy(r.Context(), p, row, all[i])
	switch {
	case err != nil:
		handleDBError(w, err, "copy not found")
		return
	case !ok:
		missing()
		return
	case !s.diskCopies.Has(all[i]):
		writeError(w, http.StatusServiceUnavailable, "copy_unavailable", "The file of this copy isn't on the server now")
		return
	}
	name := sanitizeDownloadStem(firstNonEmpty(threads[0].Code, row.ID)) + "-files-" + all[i].CheckedAt.UTC().Format("2006-01-02") + ".zip"
	out := &copyWriter{w: w, begin: func() {
		h := w.Header()
		h.Set("Content-Type", "application/zip")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "sandbox")
		h.Set("Cache-Control", "private, no-store")
		h.Set("Content-Disposition", firstNonEmpty(mime.FormatMediaType("attachment", map[string]string{"filename": name}), "attachment"))
	}}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	wait := time.AfterFunc(copyWait, func() {
		if !out.begun() {
			cancel()
		}
	})
	defer wait.Stop()
	defer out.end()
	if err := s.diskCopies.WriteZip(ctx, all[i], out); err != nil {
		log.Printf("cloud: sandbox=%s: download of a copy: %s", row.ID, errkind.Of(err))
		if out.begun() {
			panic(http.ErrAbortHandler) // cut the answer off: a part of a ZIP must not look like a whole one
		}
		writeError(w, http.StatusServiceUnavailable, "copy_unavailable", "The copy can't be read now. Try again in a minute")
	}
}
