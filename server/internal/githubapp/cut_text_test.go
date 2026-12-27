package githubapp_test

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
)

// A README and a file that are cut keep their characters whole (TON-566).
func TestRepositoryTextIsCutBetweenCharacters(t *testing.T) {
	f, uid := adasRepo(t)
	for shift := range 3 {
		text := strings.Repeat("a", shift) + strings.Repeat("字", 2000)
		f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}, Files: map[string]string{"README.md": text}})
		x := f.person(f.server(), uid).Only("acme/api", false)
		_, readme, ok, err := x.RepoReadme(f.ctx, "", 4096)
		if want := text[:4096-(4096-shift)%3]; err != nil || !ok || string(readme) != want {
			t.Errorf("shifted by %d: README of %d bytes, want %d (%v, %v)", shift, len(readme), len(want), ok, err)
		}
		file, size, truncated, ok, err := x.RepoFile(f.ctx, "README.md", "", 4096)
		if err != nil || !ok || !truncated || size != int64(len(text)) || string(file) != string(readme) {
			t.Errorf("shifted by %d: file of %d bytes, size %d, truncated %v (%v, %v)", shift, len(file), size, truncated, ok, err)
		}
	}
}
