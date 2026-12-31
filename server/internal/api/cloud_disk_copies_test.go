package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type oneCopy struct {
	missing bool
	err     error
	after   string // is written before err
}

func (c *oneCopy) Has(db.CloudSave) bool { return !c.missing }
func (c *oneCopy) WriteZip(_ context.Context, s db.CloudSave, w io.Writer) error {
	text := c.after
	if c.err == nil {
		text = "zip of " + s.ID
	}
	if text != "" {
		_, _ = io.WriteString(w, text)
	}
	return c.err
}

// copied gives the disk a checked copy that names a file.
func (d *sharedDisk) copied() db.CloudSave {
	d.t.Helper()
	ctx, hold := context.Background(), time.Hour
	if _, err := d.store.UseCloudSandbox(ctx, d.st.Row.ID); err != nil {
		d.t.Fatal(err)
	}
	r, err := d.store.TransitionCloudSandbox(ctx, d.st.Row.ID, -1, "", db.CloudSandboxPatch{ClaimFor: &hold}, nil)
	if err != nil {
		d.t.Fatal(err)
	}
	s, err := d.store.BeginCloudSaveCopy(ctx, "sav_"+strings.ReplaceAll(uuid.NewString(), "-", ""), r, 100, 1<<40, hold)
	if err != nil {
		d.t.Fatal(err)
	}
	s.Bytes, s.SHA256, s.Report.NotSaved, s.Report.Emptied = 40, "ab", []string{"two/secret-plan.pem"}, []string{"one/.secret-plan.env"}
	if err := d.store.StageCloudSave(ctx, s); err != nil {
		d.t.Fatal(err)
	}
	if _, _, err := d.store.PauseWithCloudSave(ctx, s, db.CloudSandboxPatch{}, nil); err != nil {
		d.t.Fatal(err)
	}
	return s
}

// A copy has the work of everybody on the disk. Whoever can't open one of the threads doesn't learn that there is a copy. What it
// lacks, by name, is only for the sandbox's person (TON-640); the others read that it isn't complete.
func TestOnlyReadersOfEveryThreadGetACopy(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	files := &oneCopy{}
	d.srv.SetDiskCopies(files)
	s := d.copied()
	box := "/api/cloud/sandboxes/" + d.st.Row.ID
	want := func(when, who, token string, reads bool) {
		t.Helper()
		var detail protocol.CloudSandboxDetail
		text := d.get(token, box, &detail)
		mine := who == "creator"
		if reads && (len(detail.Copies) != 1 || detail.Copies[0].Complete || mine && (!slices.Equal(detail.Copies[0].Emptied, s.Report.Emptied) || detail.Copies[0].EmptiedN != 1)) {
			t.Errorf("%s, %s: it doesn't say what the commits lack: %s", when, who, text)
		}
		if (len(detail.Copies) == 1) != reads || strings.Contains(text, "secret-plan") != (reads && mine) || strings.Contains(text, s.ID) != reads {
			t.Errorf("%s, %s: %d copies, want them %v: %s", when, who, len(detail.Copies), reads, text)
		}
		rec := d.do(token, d.teamWS.ID, http.MethodGet, box+"/copies/"+s.ID+"/download", nil)
		status := map[bool]int{true: http.StatusOK, false: http.StatusNotFound}[reads]
		if who == "its own agent" {
			status = http.StatusForbidden // no agent may ask for one at all
		}
		if rec.Code != status || strings.Contains(rec.Body.String(), "zip of") != reads {
			t.Errorf("%s, %s: download %d, want %d: %s", when, who, rec.Code, status, rec.Body)
		}
	}
	want("both open", "creator", d.creatorTok, true)
	want("both open", "viewer", d.viewerTok, true)
	want("both open", "admin", d.adminTok, true)
	want("both open", "its own agent", d.agentToken(d.owner.ID, nil), false)
	// A plain link names no workspace.
	if rec := d.do(d.creatorTok, "", http.MethodGet, box+"/copies/"+s.ID+"/download", nil); rec.Code != http.StatusOK {
		t.Errorf("a link: %d %s", rec.Code, rec.Body)
	}
	if rec := d.do(d.outsideTok, "", http.MethodGet, box+"/copies/"+s.ID+"/download", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a link that somebody outside of the workspace opens: %d", rec.Code)
	}
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	want("one is private", "creator", d.creatorTok, true)
	want("one is private", "editor", d.editorTok, false)
	want("one is private", "viewer", d.viewerTok, false)
	want("one is private", "admin", d.adminTok, false)
	d.sql(`UPDATE cloud_sandbox_members SET left_at = NOW(), saved_at = NOW() WHERE thread_id = $1`, d.joined.ID)
	want("the private one has left", "viewer", d.viewerTok, false)
	d.sql(`UPDATE projects SET only_user_id = $2 WHERE id = $1`, d.owner.ProjectID, d.creator.ID)
	d.sql(`UPDATE threads SET visibility = 'workspace' WHERE id = $1`, d.joined.ID)
	want("somebody's own project", "creator", d.creatorTok, true)
	want("somebody's own project", "admin", d.adminTok, false)
	// Only the project of another thread in the copy is somebody's own, not the one of the sandbox.
	own, err := d.store.CreateProject(context.Background(), protocol.Project{WorkspaceID: d.teamWS.ID, Name: "own " + uuid.NewString(), CreatedByUserID: d.creator.ID})
	if err != nil {
		t.Fatal(err)
	}
	d.sql(`UPDATE projects SET only_user_id = '' WHERE id = $1`, d.owner.ProjectID)
	d.sql(`UPDATE projects SET only_user_id = $2 WHERE id = $1`, own.ID, d.creator.ID)
	d.sql(`UPDATE threads SET project_id = $2 WHERE id = $1`, d.joined.ID, own.ID)
	want("a member's own project", "creator", d.creatorTok, true)
	want("a member's own project", "admin", d.adminTok, false)
}

// The sandbox can belong to another thread by now, which the reader may not know. The name of the file says nothing about it
// (TH-2784).
func TestTheNameOfAnOldCopy(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	d.srv.SetDiskCopies(&oneCopy{})
	s, ctx := d.copied(), context.Background()
	if err := d.store.JoinCloudSandbox(ctx, d.st.Row.ID, d.stranger.ID, 3); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{d.owner.ID, d.joined.ID} {
		if _, err := d.store.RetireFromCloudSandbox(ctx, d.st.Row.ID, id, nil); err != nil {
			t.Fatal(err)
		}
	}
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.stranger.ID)
	rec := d.do(d.viewerTok, "", http.MethodGet, "/api/cloud/sandboxes/"+d.st.Row.ID+"/copies/"+s.ID+"/download", nil)
	name := rec.Header().Get("Content-Disposition")
	if rec.Code != http.StatusOK || d.row().ThreadID != d.stranger.ID || strings.Contains(name, d.stranger.Code) || !strings.Contains(name, d.owner.Code) && !strings.Contains(name, d.joined.Code) {
		t.Errorf("%d, %q; the sandbox belongs to %s", rec.Code, name, d.stranger.Code)
	}
}

func TestACopyThatCannotBeRead(t *testing.T) {
	d := newSharedDisk(t, "https://github.com/acme/widgets.git")
	files := &oneCopy{missing: true}
	d.srv.SetDiskCopies(files)
	s := d.copied()
	path := "/api/cloud/sandboxes/" + d.st.Row.ID + "/copies/" + s.ID + "/download"
	if rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodGet, path, nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("its file is away: %d", rec.Code)
	}
	var detail protocol.CloudSandboxDetail
	if d.get(d.creatorTok, "/api/cloud/sandboxes/"+d.st.Row.ID, &detail); len(detail.Copies) != 0 {
		t.Error("the page offers a copy whose file is away")
	}
	files.missing, files.err = false, errors.New("bad disk")
	if rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodGet, path, nil); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Content-Disposition") != "" {
		t.Errorf("before the first byte: %d, %v", rec.Code, rec.Header())
	}
	files.after = "half"
	defer func() {
		if p := recover(); p != http.ErrAbortHandler {
			t.Errorf("after the first byte: %v, want the connection cut", p)
		}
	}()
	d.do(d.creatorTok, d.teamWS.ID, http.MethodGet, path, nil)
	t.Error("a part of a ZIP was sent as a whole one")
}
