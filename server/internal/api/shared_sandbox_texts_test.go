package api

import (
	"net/http"
	"strings"
	"testing"
)

// The reason of a failed save names files of any thread on the disk. Only somebody who can open all of them at that moment
// reads it (TH-2784's finding in #452).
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
			look("admin", d.adminTok, http.MethodDelete, "/api/projects/"+d.owner.ProjectID+"?save=1", http.StatusConflict, tc.names)
			if d.pushes.Load() == 0 {
				t.Fatal("setup: nothing was saved")
			}
			look("admin", d.adminTok, http.MethodGet, box, http.StatusOK, tc.names)
			look("admin", d.adminTok, http.MethodGet, "/api/cloud/sandboxes?projectId="+d.owner.ProjectID, http.StatusOK, tc.names)
			look("its person", d.creatorTok, http.MethodGet, box, http.StatusOK, true)
			d.onPush = nil
			look("admin", d.adminTok, http.MethodPost, box+"/save", http.StatusConflict, tc.names)
		})
	}
}
