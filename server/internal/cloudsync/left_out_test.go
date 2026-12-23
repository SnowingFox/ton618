package cloudsync

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// A copy out of a sandbox names everything that it doesn't have (TON-449). On a device nothing is named.
func TestACopyNamesWhatItLeftOut(t *testing.T) {
	for name, tc := range map[string]struct {
		file, text string
		more       func(t *testing.T, dir string)
		leftOut    []string
		skipped    []string
		work       bool // it may be what became of a file in an earlier copy
	}{
		"nothing":                    {},
		"a changed file":             {file: "notes.md", text: "x"},
		"build output":               {file: "build/report.pdf", text: "x", leftOut: []string{"build/report.pdf"}},
		"build output in a folder":   {file: "src/dist/app.js", text: "x", leftOut: []string{"src/dist/app.js"}},
		"an ignored file":            {file: "debug.log", text: "x", leftOut: []string{"debug.log"}},
		"a secret file":              {file: ".env", text: "x", leftOut: []string{".env"}},
		"a name with a colon":        {file: "notes 10:30.md", text: "x", leftOut: []string{"notes 10:30.md"}, work: true},
		"a file over the limit":      {file: "big.bin", text: string(make([]byte, 200)), skipped: []string{"big.bin"}},
		"installed packages, caches": {file: "node_modules/a/dist/x.js", text: "x", more: func(t *testing.T, d string) { put(t, d, "a/__pycache__/y.pyc", "x") }},
		"a link": {more: func(t *testing.T, d string) {
			if err := os.Symlink("/etc/hosts", filepath.Join(d, "hosts")); err != nil {
				t.Fatal(err)
			}
		}, leftOut: []string{"hosts"}, work: true},
		"a repository inside": {file: "tool/a.txt", text: "x", more: func(t *testing.T, d string) {
			if out, err := exec.Command("git", "init", "-q", filepath.Join(d, "tool")).CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, out)
			}
		}, leftOut: []string{"tool/"}, work: true},
		"a folder that nobody can read": {file: "locked/work.txt", text: "x", more: func(t *testing.T, d string) {
			if err := os.Chmod(filepath.Join(d, "locked"), 0); err != nil {
				t.Fatal(err)
			}
		}, leftOut: []string{"locked/"}, work: true},
		"a file that got an ignored name": {more: func(t *testing.T, d string) {
			if err := os.Rename(filepath.Join(d, "old.txt"), filepath.Join(d, "real.log")); err != nil {
				t.Fatal(err)
			}
		}, leftOut: []string{"real.log"}},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "a folder that nobody can read" && os.Geteuid() == 0 {
				t.Skip("root can read every folder")
			}
			dir := t.TempDir()
			t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "locked"), 0o700) })
			limits := Limits{Files: 100, Bytes: 10000, FileBytes: 100}
			for file, text := range map[string]string{".gitignore": "*.log\n", "old.txt": "old"} {
				put(t, dir, file, text)
			}
			base, err := walk(context.Background(), dir, nil, limits, &Summary{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.file != "" {
				put(t, dir, tc.file, tc.text)
			}
			if tc.more != nil {
				tc.more(t, dir)
			}
			s := Summary{names: true}
			if err := pack(context.Background(), dir, base, limits, &s, io.Discard); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(s.LeftOut, tc.leftOut) || s.LeftOutCount != len(tc.leftOut) || !slices.Equal(s.Skipped, tc.skipped) {
				t.Errorf("left out %q (%d), skipped %q, want %q and %q", s.LeftOut, s.LeftOutCount, s.Skipped, tc.leftOut, tc.skipped)
			}
			if s.Partial != tc.work {
				t.Errorf("the work may be among them: %v, want %v", s.Partial, tc.work)
			}
			device := Summary{}
			if err := pack(context.Background(), dir, base, limits, &device, io.Discard); err != nil || len(device.LeftOut) != 0 || device.LeftOutCount != 0 {
				t.Errorf("a device names %q, %v", device.LeftOut, err)
			}
			if device.ManifestHash != s.ManifestHash {
				t.Error("naming changes what is copied")
			}
		})
	}
}

// A long list ends, and its number is still right.
func TestTheNamesOfACopyHaveALimit(t *testing.T) {
	s := Summary{names: true}
	for range maxLeftOutNames + 5 {
		s.leaveOut("x.log", false)
	}
	if len(s.LeftOut) != maxLeftOutNames || s.LeftOutCount != maxLeftOutNames+5 {
		t.Errorf("%d names, count %d", len(s.LeftOut), s.LeftOutCount)
	}
}

// The names of files on a person's own device stay there: its upload only counts them, as before.
func TestADeviceNamesNothing(t *testing.T) {
	dir, ep := t.TempDir(), &Endpoint{}
	t.Cleanup(ep.CloseAll)
	put(t, dir, "notes.md", "x")
	put(t, dir, ".env", "A=1")
	put(t, dir, "build/private-name.txt", "x")
	out, err := ep.Handle(context.Background(), Request{Action: "pack", Kind: Folder, Dir: dir}, false)
	if err != nil {
		t.Fatal(err)
	}
	if s := out.Summary; s.Files != 1 || s.Secrets != 1 || len(s.LeftOut) != 0 || s.LeftOutCount != 0 || s.Partial {
		t.Errorf("a device says %+v", s)
	}
}
