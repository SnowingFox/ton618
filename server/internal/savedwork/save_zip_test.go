package savedwork

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// unpack puts a ZIP file into a new folder, as a program of a person would, and returns that and the names in it.
func unpack(t *testing.T, raw []byte) (dir string, names []string) {
	t.Helper()
	dir = t.TempDir()
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	must(t, err)
	modes := map[string]os.FileMode{}
	for _, f := range z.File {
		names = append(names, f.Name)
		to := filepath.Join(dir, filepath.FromSlash(f.Name))
		in, err := f.Open()
		must(t, err)
		b, err := io.ReadAll(in)
		must(t, err)
		switch mode := f.Mode(); {
		case mode.IsDir():
			must(t, os.MkdirAll(to, 0o700))
			modes[to] = mode.Perm()
		case mode&os.ModeSymlink != 0:
			must(t, os.Symlink(string(b), to))
		default:
			must(t, os.MkdirAll(filepath.Dir(to), 0o700))
			must(t, os.WriteFile(to, b, 0o600))
			must(t, os.Chmod(to, mode.Perm()))
		}
	}
	for to, mode := range modes {
		must(t, os.Chmod(to, mode))
	}
	t.Cleanup(func() { RemoveRestored(dir) })
	return dir, names
}

// The ZIP file has the same work as the sandbox, with Git's own state, wherever it is unpacked.
func TestAZipHasEverything(t *testing.T) {
	r := everything(t)
	raw := save(t, r.dir, roomy)
	tmp := t.TempDir()
	var out bytes.Buffer
	must(t, ZipSave(context.Background(), bytes.NewReader(raw), tmp, roomy, &out))
	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("%d folders left behind, %v", len(left), err)
	}
	dir, names := unpack(t, out.Bytes())
	was, err := TakeInventory(context.Background(), r.dir)
	must(t, err)
	got, err := TakeInventory(context.Background(), filepath.Join(dir, zipFolder))
	must(t, err)
	was.Files.Installed = nil
	if !was.Same(got) {
		t.Errorf("files same: %v, git same: %v\n%+v\n%+v", was.Files.Same(got.Files), was.Git.Same(got.Git), got.Doubts(), got.Files.Repositories)
	}
	if !slices.Contains(names, "NOT IN THIS COPY.txt") {
		t.Errorf("nothing says that the packages are missing: %q", names)
	}
}

func TestAZipSaysWhatIsMissing(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "report.md", "text\n")
	put(t, dir, ".env", "A=1")
	var out bytes.Buffer
	must(t, ZipSave(context.Background(), bytes.NewReader(save(t, dir, roomy)), t.TempDir(), roomy, &out))
	at, _ := unpack(t, out.Bytes())
	note, err := os.ReadFile(filepath.Join(at, "NOT IN THIS COPY.txt"))
	if err != nil || !strings.Contains(string(note), ".env") {
		t.Errorf("%q, %v", note, err)
	}
}

// A file that has changed on the server's disk gives no whole ZIP.
func TestAZipOfASpoiledSave(t *testing.T) {
	dir := t.TempDir()
	put(t, dir, "report.md", strings.Repeat("some text\n", 1000))
	raw := save(t, dir, roomy)
	for name, bad := range map[string][]byte{"cut": raw[:len(raw)-9], "one byte": append(append(slices.Clone(raw[:len(raw)/2]), raw[len(raw)/2]^1), raw[len(raw)/2+1:]...)} {
		var out bytes.Buffer
		err := ZipSave(context.Background(), bytes.NewReader(bad), t.TempDir(), roomy, &out)
		_, zerr := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err == nil || zerr == nil {
			t.Errorf("%s: %v, and the ZIP opens: %v", name, err, zerr == nil)
		}
	}
}
