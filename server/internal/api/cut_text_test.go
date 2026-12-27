package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// longTexts are longer than size, with characters of 3 and 4 bytes that a cut at any number of bytes falls into (TON-566).
func longTexts(size int) map[string]string {
	out := map[string]string{}
	for _, char := range []string{"字", "🔥"} {
		for shift := range len(char) {
			out[char+" after "+strings.Repeat("a", shift)] = strings.Repeat("a", shift) + strings.Repeat(char, size/len(char)+100)
		}
	}
	return out
}

func TestLongTextIsNotBinary(t *testing.T) {
	for name, text := range longTexts(8192) {
		if looksBinary([]byte(text)) {
			t.Errorf("%s: a text counts as binary", name)
		}
	}
	noise := make([]byte, 9000) // bytes that are no text, and no zero among them
	for i := range noise {
		noise[i] = byte(0x80 + i%0x7f)
	}
	for name, b := range map[string][]byte{
		"a zero": []byte(strings.Repeat("字", 100) + "\x00" + strings.Repeat("字", 4000)), "noise": noise, "short noise": noise[:40],
		"another encoding": []byte(strings.Repeat("\xd7\xd6\xb7\xfb", 3000)), "half a character at the end of a short file": []byte("abc\xe5\xad"),
	} {
		if !looksBinary(b) {
			t.Errorf("%s: counts as text", name)
		}
	}
}

func TestProjectFileShowsLongText(t *testing.T) {
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", ""))
	router := NewServer(Dependencies{Config: config.Load(), DB: openAPITestDB(t), NodeHub: hub}).Router()
	dir := t.TempDir()
	read := func(content string) protocol.ProjectFileContent {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "说明.md"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		q := url.Values{"cwd": {dir}, "path": {"说明.md"}}
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/targets/"+db.DefaultLocalTargetID+"/file?"+q.Encode(), nil))
		var got protocol.ProjectFileContent
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %v %.200s", rec.Code, err, rec.Body)
		}
		return got
	}
	for name, text := range longTexts(8192) {
		if got := read(text); got.Binary || got.Truncated || got.Content != text {
			t.Errorf("%s: binary %v, truncated %v, %d of %d bytes", name, got.Binary, got.Truncated, len(got.Content), len(text))
		}
	}
	for name, text := range longTexts(maxProjectFileBytes) { // more than is shown
		got := read(text)
		if got.Binary || !got.Truncated || !strings.HasPrefix(text, got.Content) || len(got.Content) < maxProjectFileBytes-3 || got.Size != int64(len(text)) {
			t.Errorf("%s, too long: binary %v, truncated %v, %d bytes, ends with %q", name, got.Binary, got.Truncated, len(got.Content), got.Content[max(0, len(got.Content)-6):])
		}
	}
	if got := read(strings.Repeat("\x89PNG\x00字", 2000)); !got.Binary || got.Content != "" {
		t.Errorf("a binary file: binary %v, %d bytes", got.Binary, len(got.Content))
	}
}

func TestReadmeKeepsCharactersWhole(t *testing.T) {
	for name, text := range longTexts(4096) {
		cut := text[:4096] // what the computer sends
		got := parseProjectOverviewOutput("p", "__TON_README_PATH__=README.md\n__TON_README_B64_BEGIN__\n"+base64.StdEncoding.EncodeToString([]byte(cut))+"\n__TON_README_B64_END__\n", false)
		if !utf8.ValidString(got.ReadmeContent) || !strings.HasPrefix(cut, got.ReadmeContent) || len(got.ReadmeContent) < 4093 {
			t.Errorf("%s: %d bytes, ends with %q", name, len(got.ReadmeContent), got.ReadmeContent[max(0, len(got.ReadmeContent)-6):])
		}
		if ex := strings.TrimSuffix(got.ReadmeExcerpt, "…"); ex == got.ReadmeExcerpt || !strings.HasPrefix(text, ex) || !utf8.ValidString(ex) || len(ex) < 236 {
			t.Errorf("%s: excerpt %q", name, got.ReadmeExcerpt)
		}
	}
}

// The database refuses half a character: a computer with a long name could not be connected.
func TestLongNamesStayText(t *testing.T) {
	for name, text := range longTexts(255) {
		if got := clip(text, 255); !utf8.ValidString(got) || !strings.HasPrefix(text, got) || len(got) < 252 {
			t.Errorf("%s: %q", name, got)
		}
	}
}
