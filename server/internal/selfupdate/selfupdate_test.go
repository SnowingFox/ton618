package selfupdate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		latest, current string
		newer           bool
	}{
		{"v0.2.2", "v0.2.1", true},
		{"0.3.0", "v0.2.9", true},
		{"v1.0.0", "0.9.9", true},
		{"v0.2.1", "0.2.1", false},
		{"v0.2.0", "v0.2.1", false},
		{"v0.3.0", "v0.3.0-rc.2", true},
		{"v0.3.0-rc.2", "v0.3.0-rc.1", true},
		{"v0.3.0-rc.10", "v0.3.0-rc.9", true},
		{"v0.3.0-rc.1", "v0.3.0", false},
		// git describe: a build past v0.2.1 is newer than v0.2.1 and older than v0.2.2.
		{"v0.2.1", "v0.2.1-3-gabc1234", false},
		{"v0.2.2", "v0.2.1-3-gabc1234", true},
		{"v0.2.2", "v0.2.1-3-gabc1234-dirty", true},
		// Not versions: never "newer".
		{"v0.2.2", "dev", false},
		{"v0.2.2", "31d87f7", false},
		{"", "v0.2.1", false},
		{"latest", "v0.2.1", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.latest, c.current); got != c.newer {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", c.latest, c.current, got, c.newer)
		}
	}
	for _, v := range []string{"v0.2.1", "0.3.0", "v0.3.0-rc.1"} {
		if !IsRelease(v) {
			t.Errorf("IsRelease(%q) = false", v)
		}
	}
	for _, v := range []string{"dev", "", "v0.2.1-3-gabc1234", "v0.2.1-dirty", "31d87f7"} {
		if IsRelease(v) {
			t.Errorf("IsRelease(%q) = true", v)
		}
	}
	if !Same("v0.2.1", "0.2.1") || Same("v0.2.1", "v0.2.2") {
		t.Fatal("Same")
	}
	if Display("0.2.1") != "v0.2.1" || Display("v0.2.1") != "v0.2.1" || Display("dev") != "dev" {
		t.Fatal("Display")
	}
}

func TestParseChecksums(t *testing.T) {
	sums := ParseChecksums("8854fd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7  ton618-daemon-darwin-arm64\r\n" +
		"AAAAfd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7 *galaxia-daemon-linux-amd64\n" +
		"not a line\n")
	if sums["ton618-daemon-darwin-arm64"] != "8854fd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7" {
		t.Fatalf("sums = %v", sums)
	}
	if sums["galaxia-daemon-linux-amd64"] != "aaaafd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7" || len(sums) != 2 {
		t.Fatalf("sums = %v", sums)
	}
}

// A release of either name (ton618-daemon-* up to 0.2.x, galaxia-daemon-* from 0.3.0) is
// found, with its own checksums file or the release-wide SHA256SUMS.txt.
func TestGitHubReleaseAssetsAcrossRename(t *testing.T) {
	old := GitHubRelease{TagName: "v0.2.1", Assets: []GitHubAsset{
		{Name: "ton618-daemon-darwin-arm64", URL: "https://github.com/o/r/releases/download/v0.2.1/ton618-daemon-darwin-arm64", Digest: "sha256:ABC"},
		{Name: "ton618-daemon-checksums.txt", URL: "https://github.com/o/r/releases/download/v0.2.1/ton618-daemon-checksums.txt"},
	}}
	got := old.For("darwin", "arm64")
	if got.AssetName != "ton618-daemon-darwin-arm64" || got.SHA256 != "abc" || got.ChecksumsURL == "" || got.Version != "v0.2.1" {
		t.Fatalf("old = %+v", got)
	}
	renamed := GitHubRelease{TagName: "v0.3.0", Assets: []GitHubAsset{
		{Name: "galaxia-daemon-linux-amd64", URL: "https://github.com/o/r/releases/download/v0.3.0/galaxia-daemon-linux-amd64"},
		{Name: "SHA256SUMS.txt", URL: "https://github.com/o/r/releases/download/v0.3.0/SHA256SUMS.txt"},
	}}
	got = renamed.For("linux", "amd64")
	if got.AssetName != "galaxia-daemon-linux-amd64" || got.ChecksumsURL == "" {
		t.Fatalf("renamed = %+v", got)
	}
	if got := renamed.For("darwin", "arm64"); got.URL != "" || got.Message == "" || got.Version != "v0.3.0" {
		t.Fatalf("missing platform = %+v", got)
	}
	noSums := GitHubRelease{TagName: "v0.3.1", Assets: []GitHubAsset{{Name: "galaxia-daemon-linux-amd64", URL: "https://x"}}}
	if got := noSums.For("linux", "amd64"); got.URL != "" || got.Message == "" {
		t.Fatalf("no checksums must not offer a download: %+v", got)
	}
}

func TestGitHubLatestRelease(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_ = json.NewEncoder(w).Encode(GitHubRelease{TagName: "v0.2.2"})
	}))
	defer srv.Close()
	rel, err := GitHub{APIBase: srv.URL, Repo: "o/r"}.LatestRelease(context.Background())
	if err != nil || rel.TagName != "v0.2.2" || path != "/repos/o/r/releases/latest" {
		t.Fatalf("rel = %+v, %v, %s", rel, err, path)
	}
	drafts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(GitHubRelease{TagName: "v9.0.0", Prerelease: true})
	}))
	defer drafts.Close()
	if _, err := (GitHub{APIBase: drafts.URL}).LatestRelease(context.Background()); err != ErrNoRelease {
		t.Fatalf("prerelease must not be offered: %v", err)
	}
}

func TestFromDir(t *testing.T) {
	dir := t.TempDir()
	if _, ok := FromDir(dir, "https://s/downloads/daemon", "linux", "amd64"); ok {
		t.Fatal("an empty dir hosts no builds")
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ton618-daemon-linux-amd64", "bin")
	write("ton618-daemon-checksums.txt", "8854fd25968e2c01196d33edba0de8619cc11ec4d869eb9af174b142372b12b7  ton618-daemon-linux-amd64\n")
	rel, ok := FromDir(dir, "https://s/downloads/daemon/", "linux", "amd64")
	if !ok || rel.URL != "" || rel.Message == "" {
		t.Fatalf("without a version file nothing is offered: %+v", rel)
	}
	write("ton618-daemon-version.txt", "v0.2.2\n")
	rel, _ = FromDir(dir, "https://s/downloads/daemon/", "linux", "amd64")
	if rel.Version != "v0.2.2" || rel.URL != "https://s/downloads/daemon/ton618-daemon-linux-amd64" ||
		rel.ChecksumsURL != "https://s/downloads/daemon/ton618-daemon-checksums.txt" || rel.Source != "server" {
		t.Fatalf("rel = %+v", rel)
	}
	if rel, _ := FromDir(dir, "https://s", "darwin", "arm64"); rel.URL != "" || rel.Message == "" {
		t.Fatalf("missing platform = %+v", rel)
	}
}
