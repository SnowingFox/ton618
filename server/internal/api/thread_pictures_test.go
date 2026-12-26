package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// changedScript runs a command at one place of every script.
type changedScript struct {
	target.ExecutionTarget
	t        *testing.T
	at, with string
}

func (c changedScript) ExecOnce(ctx context.Context, r target.ExecRequest) (*target.ExecResult, error) {
	if strings.Count(r.Command, c.at) != 1 {
		c.t.Errorf("%q stands in the script %d times", c.at, strings.Count(r.Command, c.at))
	}
	r.Command = strings.Replace(r.Command, c.at, c.with+c.at, 1)
	return c.ExecutionTarget.ExecOnce(ctx, r)
}

// A picture that becomes a link to another file after it was looked up doesn't show that file, whenever it happens.
func TestAPictureThatIsSwappedForALink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pic := target.ShellQuote(dir + "/pic.png")
	swap := "rm -f " + pic + "; ln -s " + target.ShellQuote(dir+"/secret") + " " + pic + "\n"
	local := target.NewLocalTarget("", t.TempDir(), nil)
	for name, c := range map[string]struct {
		at, with string
		status   int
	}{
		"nothing happens":            {"\n(open_file ", "", http.StatusOK},
		"before it is checked":       {"\n(open_file ", "\n" + swap, http.StatusNotFound},
		"between check and reading":  {"\nopen_file ", "\n" + swap, http.StatusNotFound},
		"between the two times read": {"open_again || ", "{ " + strings.TrimSpace(swap) + "; } && ", http.StatusNotFound},
	} {
		_ = os.Remove(dir + "/pic.png")
		for file, text := range map[string]string{"pic.png": "picture", "secret": madeUp} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		img, status, code, _ := readTargetImage(context.Background(), changedScript{local, t, c.at, c.with}, pic, imageConditions{})
		if status != c.status || strings.Contains(string(img.data), madeUp) || (status == http.StatusOK) != (string(img.data) == "picture") {
			t.Errorf("%s: %d %s, %q", name, status, code, img.data)
		}
	}
}
