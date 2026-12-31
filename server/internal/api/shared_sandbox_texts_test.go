package api

import (
	"net/http"
	"strings"
	"testing"
)

// The reason of a failed save names files of any thread on the disk. Only the sandbox's person reads it (TON-640), and only while
// they can open all of the threads (TH-2784's finding in #452).
func TestOnlyReadersOfEveryThreadLearnWhatIsNotSaved(t *testing.T) {
	const file = "draft-family-452.pem"
	for name, tc := range map[string]struct {
		private func(d *savedDisk) []string // made private, by id
		during  bool
		names   bool
	}{
		"all can be opened":                {func(d *savedDisk) []string { return nil }, false, true},
		"both private before the save":     {func(d *savedDisk) []string { return []string{d.owner.ID, d.joined.ID} }, false, false},
		"both private during the save":     {func(d *savedDisk) []string { return []string{d.owner.ID, d.joined.ID} }, true, false},
		"only the one with the file is":    {func(d *savedDisk) []string { return []string{d.joined.ID} }, false, false},
		"only that one, during the save":   {func(d *savedDisk) []string { return []string{d.joined.ID} }, true, false},
		"only the sandbox's own thread is": {func(d *savedDisk) []string { return []string{d.owner.ID} }, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := newSavedDisk(t)
			d.write(d.joinDir, file, "sample plain text\n")
			d.write(d.joinDir, "report.md", "notes\n")
			hide := func() {
				for _, id := range tc.private(d) {
					d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, id)
				}
			}
			if tc.during {
				d.onPush = func(w http.ResponseWriter, r *http.Request, next http.Handler) { next.ServeHTTP(w, r); hide() }
			} else {
				hide()
			}
			box := "/api/cloud/sandboxes/" + d.st.Row.ID
			look := func(who, token, method, path string, status int, names bool) {
				t.Helper()
				rec := d.do(token, d.teamWS.ID, method, path, map[string]any{})
				if rec.Code != status || strings.Contains(rec.Body.String(), file) != names {
					t.Errorf("%s, %s %s: %d, names the file: %v, want %d, %v: %s", who, method, path, rec.Code, !names, status, names, rec.Body)
				}
			}
			look("admin", d.adminTok, http.MethodDelete, "/api/projects/"+d.owner.ProjectID+"?save=1", http.StatusConflict, false)
			if d.pushes.Load() == 0 {
				t.Fatal("setup: nothing was saved")
			}
			look("admin", d.adminTok, http.MethodGet, box, http.StatusOK, false)
			look("admin", d.adminTok, http.MethodGet, "/api/cloud/sandboxes?projectId="+d.owner.ProjectID, http.StatusOK, false)
			look("its person", d.creatorTok, http.MethodGet, box, http.StatusOK, true)
			d.onPush = nil
			look("admin", d.adminTok, http.MethodPost, box+"/save", http.StatusConflict, false)
		})
	}
}

// Somebody who leaves the workspace while the server saves for them gets no answer about the sandbox, good or bad.
func TestAnAnswerAfterASaveIsForWhoIsStillThere(t *testing.T) {
	for name, file := range map[string]string{"everything is saved": "report.md", "a file is not": "draft-family-452.pem"} {
		t.Run(name, func(t *testing.T) {
			d := newSavedDisk(t)
			d.write(d.joinDir, "notes.md", "notes\n")
			d.write(d.joinDir, file, "sample plain text\n")
			d.onPush = func(w http.ResponseWriter, r *http.Request, next http.Handler) {
				next.ServeHTTP(w, r)
				d.sql(`DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, d.teamWS.ID, d.admin.ID)
			}
			rec := d.do(d.adminTok, d.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+d.st.Row.ID+"/save", map[string]any{})
			if body := rec.Body.String(); rec.Code != http.StatusNotFound || strings.Contains(body, file) || strings.Contains(body, d.joined.ID) {
				t.Errorf("%d %s", rec.Code, body)
			}
			if d.pushes.Load() == 0 || d.at("ton/b", "notes.md") == "" {
				t.Error("setup: nothing was saved")
			}
		})
	}
}
