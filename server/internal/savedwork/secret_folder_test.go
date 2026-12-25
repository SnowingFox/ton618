package savedwork

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A folder that the copy itself calls secret and leaves out on the disk: is its content there through Git?
func TestAFolderIsSecretInGitAsOnTheDisk(t *testing.T) {
	for _, folder := range []string{".aws", "credentials", "gcp-credentials", "id_prod", "db-credentials.txt"} {
		for _, how := range []string{"committed", "staged"} {
			t.Run(folder+" "+how, func(t *testing.T) {
				t.Parallel()
				r := newRepo(t)
				put(t, r.dir, "r/deploy/"+folder+"/prod.txt", password)
				if how == "committed" {
					r.commit("x")
				} else {
					r.git("r", "add", "-f", ".")
				}
				raw := save(t, r.dir, roomy)
				p, err := check(t, raw)
				must(t, err)
				named := slices.Contains(p.NotSaved, "r/deploy/"+folder)
				var out bytes.Buffer
				must(t, ZipSave(t.Context(), bytes.NewReader(raw), t.TempDir(), roomy, &out))
				dir, _ := unpack(t, out.Bytes())
				objects, _ := exec.Command("git", "-C", filepath.Join(dir, zipFolder, "r"), "cat-file", "--batch-all-objects", "--batch").Output()
				in := bytes.Contains(objects, []byte(password))
				t.Logf("left out on the disk and named=%v, in the ZIP through Git=%v, complete=%v notSaved=%q emptied=%q", named, in, p.Complete, p.NotSaved, p.Emptied)
				if named && in {
					t.Errorf("the note says that %s is not in the copy, and its content is", strings.Join(p.NotSaved, ", "))
				}
			})
		}
	}
}
