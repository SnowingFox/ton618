package cloudsync

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/klauspost/compress/zstd"
)

const maxManifest = 16 << 20

func pack(ctx context.Context, dir string, base manifest, l Limits, s *Summary, w io.Writer) error {
	l = l.Normalized()
	m, err := walk(ctx, dir, base, l, s)
	if err != nil {
		return err
	}
	if m == nil {
		m = manifest{}
	}
	data, err := json.Marshal(m)
	if err != nil || len(data) > maxManifest {
		return errors.New("file manifest too large")
	}
	sum := sha256.Sum256(data)
	s.ManifestHash = hex.EncodeToString(sum[:])
	s.Empty = len(m) == 0

	z, err := zstd.NewWriter(w, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		return err
	}
	defer z.Close()
	tw := tar.NewWriter(z)
	if err = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: int64(len(data))}); err != nil {
		return err
	}
	if _, err = tw.Write(data); err != nil {
		return err
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, e := range m {
		if err = ctx.Err(); err != nil {
			return err
		}
		if e.Hash == "" {
			continue
		}
		st, err := regular(r, e.Path)
		if err != nil {
			return err
		}
		if err = tw.WriteHeader(&tar.Header{Name: "files/" + e.Path, Size: e.Size, Mode: 0600}); err != nil {
			return err
		}
		fp, err := copyFile(r, e.Path, st, tw)
		if err != nil {
			return err
		}
		if fp != e.fingerprint {
			return fmt.Errorf("%s changed during copy", e.Path)
		}
	}
	if err = tw.Close(); err != nil {
		return err
	}
	return z.Close()
}

// EmptyArchive is the archive of an empty folder: the baseline of files that were never uploaded.
func EmptyArchive() ([]byte, error) {
	var buf bytes.Buffer
	z, err := zstd.NewWriter(&buf, zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(z)
	if err = tw.WriteHeader(&tar.Header{Name: "manifest.json", Mode: 0600, Size: 2}); err == nil {
		_, err = tw.Write([]byte("[]"))
	}
	if err = errors.Join(err, tw.Close(), z.Close()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// unpack validates every header, path, size bound, baseline precondition, and per-file sha256.
// A changes archive never decides which device files may be replaced: its Before fingerprints
// are checked against the independently retained original baseline manifest.
func unpack(reader io.Reader, l Limits, changes bool, base manifest, visit func(entry, io.Reader) error) (manifest, error) {
	l = l.Normalized()
	z, err := zstd.NewReader(reader, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(32<<20))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	tr := tar.NewReader(io.LimitReader(z, l.WireLimit()+maxManifest))
	h, err := tr.Next()
	if err != nil || h.Typeflag != tar.TypeReg || h.Name != "manifest.json" || h.Size < 0 || h.Size > maxManifest {
		return nil, errors.New("invalid folder manifest")
	}
	data, err := io.ReadAll(io.LimitReader(tr, maxManifest+1))
	if err != nil || int64(len(data)) > maxManifest {
		return nil, errors.New("invalid folder manifest")
	}
	var m manifest
	if err = json.Unmarshal(data, &m); err != nil || len(m) > l.Files {
		return nil, errors.New("invalid file count or manifest")
	}
	old := map[string]fingerprint{}
	for _, e := range base {
		old[e.Path] = e.fingerprint
	}
	var total int64
	for i, e := range m {
		fp, existed := old[e.Path]
		if !safe(e.Path) || ignored(e.Path) || (i > 0 && e.Path <= m[i-1].Path) ||
			e.Size < 0 || e.Size > l.FileBytes || e.Size > l.Bytes-total ||
			(!changes && e.Before != nil) ||
			existed != (e.Before != nil) || (existed && fp != *e.Before) {
			return nil, errors.New("invalid folder entry or baseline")
		}
		total += e.Size
		if e.Hash == "" {
			if !existed || e.Size != 0 {
				return nil, errors.New("invalid deletion")
			}
			if err = visit(e, nil); err != nil {
				return nil, err
			}
			continue
		}
		h, err = tr.Next()
		if err != nil || h.Typeflag != tar.TypeReg || h.Name != "files/"+e.Path || h.Size != e.Size {
			return nil, errors.New("unexpected archive entry")
		}
		sum := sha256.New()
		if err = visit(e, io.TeeReader(tr, sum)); err != nil {
			return nil, err
		}
		if hex.EncodeToString(sum.Sum(nil)) != e.Hash {
			return nil, errors.New("file checksum mismatch")
		}
	}
	if _, err = tr.Next(); err != io.EOF {
		return nil, errors.New("unexpected archive contents")
	}
	return m, nil
}

func mode(e entry) fs.FileMode {
	if e.Exec {
		return 0700
	}
	return 0600
}

func extract(r *os.Root) func(entry, io.Reader) error {
	return func(e entry, in io.Reader) error {
		if in == nil {
			return nil
		}
		if err := r.MkdirAll(filepath.Dir(e.Path), 0700); err != nil {
			return err
		}
		f, err := r.OpenFile(e.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode(e))
		if err != nil {
			return err
		}
		_, err = io.Copy(f, in)
		return errors.Join(err, f.Close())
	}
}

func extractReplace(r *os.Root) func(entry, io.Reader) error {
	return func(e entry, in io.Reader) error {
		if in == nil {
			if err := r.Remove(e.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
		if err := r.MkdirAll(filepath.Dir(e.Path), 0700); err != nil {
			return err
		}
		tmp := filepath.Join(filepath.Dir(e.Path), ".cloud-restore-"+uuid.NewString())
		f, err := r.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode(e))
		if err != nil {
			return err
		}
		defer r.Remove(tmp)
		_, err = io.Copy(f, in)
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		return r.Rename(tmp, e.Path)
	}
}

func discard(_ entry, in io.Reader) error {
	if in == nil {
		return nil
	}
	_, err := io.Copy(io.Discard, in)
	return err
}

// restore unpacks a base folder archive into a new sandbox directory, initializes a
// sandbox-only git baseline commit, and saves the baseline manifest under .git/cloud-base.json.
func restore(ctx context.Context, dir string, in io.Reader, l Limits) error {
	return restoreWithChanges(ctx, dir, in, nil, l)
}

// restoreWithChanges unpacks base into an atomic sibling staging directory, creates the
// sandbox-only baseline commit and .git/cloud-base.json, replays optional changes on top,
// and only renames into dir on full success (so a partial failure never leaves a broken dir).
func restoreWithChanges(ctx context.Context, dir string, baseIn, changesIn io.Reader, l Limits) error {
	l = l.Normalized()
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if _, err := os.Lstat(dir); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".cloud-restore-*")
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()
	r, err := os.OpenRoot(stage)
	if err != nil {
		return err
	}
	defer r.Close()
	m, err := unpack(baseIn, l, false, nil, extract(r))
	if err != nil {
		return err
	}
	g := git{ctx: ctx, dir: stage}
	if _, err = g.cmd("init", "--template=", "-q"); err != nil {
		return err
	}
	if _, err = g.cmd("add", "-f", "--all", "--", "."); err != nil {
		return err
	}
	if _, err = g.cmd("commit", "--allow-empty", "-q", "-m", "Cloud folder baseline"); err != nil {
		return err
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err = r.WriteFile(".git/cloud-base.json", data, 0600); err != nil {
		return err
	}
	if changesIn != nil {
		if _, err = unpack(changesIn, l, true, m, extractReplace(r)); err != nil {
			return err
		}
	}
	_ = r.Close()
	if err := os.Rename(stage, dir); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func baseline(dir string) (manifest, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	f, err := r.Open(".git/cloud-base.json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var m manifest
	err = json.NewDecoder(io.LimitReader(f, maxManifest)).Decode(&m)
	return m, err
}

// Applied describes the outcome of applying a cloud change set back to a device folder.
type Applied struct {
	Files     int      `json:"files"`
	Conflicts []string `json:"conflicts,omitempty"`
}

// apply stages and verifies the entire change set against original before mutating dir.
// Unchanged local files are replaced atomically; conflicts are written beside the local file
// as <name>.cloud (never overwriting an existing .cloud copy or following symlinks).
func apply(ctx context.Context, dir string, in, original io.Reader, l Limits) (Applied, error) {
	l = l.Normalized()
	var out Applied
	base, err := unpack(original, l, false, nil, discard)
	if err != nil {
		return out, err
	}
	tmp, err := os.MkdirTemp("", "cloud-changes-")
	if err != nil {
		return out, err
	}
	defer os.RemoveAll(tmp)
	stage, err := os.OpenRoot(tmp)
	if err != nil {
		return out, err
	}
	defer stage.Close()
	m, err := unpack(in, l, true, base, extract(stage))
	if err != nil {
		return out, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return out, err
	}
	defer root.Close()
	if err = precheckApply(ctx, root, m); err != nil {
		return out, err
	}
	for _, e := range m {
		if err = ctx.Err(); err != nil {
			return out, err
		}
		if err = applyFile(root, stage, e, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

// precheckApply verifies every manifest entry's parent chain and leaf stat before apply mutates
// any file in root so an unsafe parent (symlink or conflicting non-directory ancestor) aborts with
// zero side effects instead of partially applying and creating .cloud.2/.cloud.3 copies on retry.
// Non-regular leaf collisions (e.g. a file locally replaced by a directory or symlink) are allowed
// here because applyFile preserves them untouched and writes Cloud's copy beside them as <path>.cloud.
func precheckApply(ctx context.Context, root *os.Root, m manifest) error {
	willCleanDelete := make(map[string]bool)
	for _, e := range m {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !safe(e.Path) {
			return fmt.Errorf("unsafe file name %q", e.Path)
		}
		parentMissing := false
		if dir := filepath.Dir(e.Path); dir != "." {
			prefix := ""
			for _, seg := range strings.Split(dir, "/") {
				if prefix == "" {
					prefix = seg
				} else {
					prefix += "/" + seg
				}
				st, err := root.Lstat(prefix)
				if err != nil {
					if errors.Is(err, fs.ErrNotExist) {
						parentMissing = true
						break
					}
					return err
				}
				if !st.IsDir() {
					if willCleanDelete[prefix] {
						parentMissing = true
						break
					}
					return fmt.Errorf("unsafe parent of %q", e.Path)
				}
			}
		}
		if parentMissing {
			continue
		}
		st, err := root.Lstat(e.Path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return err
		}
		if st.Mode().IsRegular() && e.Hash == "" && e.Before != nil && st.Size() <= max(1<<30, e.Size) {
			cur, cerr := copyFile(root, e.Path, st, io.Discard)
			if cerr != nil {
				return cerr
			}
			if cur == *e.Before {
				willCleanDelete[e.Path] = true
			}
		}
	}
	return nil
}

func applyFile(root, stage *os.Root, e entry, out *Applied) error {
	p := e.Path
	st, err := regular(root, p)
	missing := errors.Is(err, fs.ErrNotExist)
	nonRegularLeaf := errors.Is(err, errNotRegular)
	if err != nil && !missing && !nonRegularLeaf {
		return err
	}
	var cur fingerprint
	if !missing && !nonRegularLeaf {
		if st.Size() <= max(1<<30, e.Size) {
			cur, err = copyFile(root, p, st, io.Discard)
			if err != nil {
				return err
			}
		}
		if e.Hash != "" && cur == e.fingerprint {
			return nil
		}
	} else if missing && e.Hash == "" {
		return nil
	}
	conflict := nonRegularLeaf || missing != (e.Before == nil) || (!missing && e.Before != nil && cur != *e.Before)
	if conflict {
		p += ".cloud"
	}
	if err = root.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	if e.Hash == "" && !conflict {
		if err = root.Remove(p); err != nil {
			return err
		}
		out.Files++
		return nil
	}
	tmp := filepath.Join(filepath.Dir(p), ".cloud-"+uuid.NewString())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode(e))
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if e.Hash == "" {
		_, err = io.WriteString(f, "Cloud deleted this file. Your local edits were kept.\n")
	} else {
		var src *os.File
		src, err = stage.Open(e.Path)
		if err == nil {
			_, err = io.Copy(f, src)
			src.Close()
		}
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if conflict || missing {
		for i := 2; ; i++ {
			err = root.Link(tmp, p)
			if !errors.Is(err, fs.ErrExist) || !conflict {
				break
			}
			if i > 100 {
				return errors.New("too many conflict copies")
			}
			p = fmt.Sprintf("%s.cloud.%d", e.Path, i)
		}
	} else {
		now, x := regular(root, p)
		if x != nil || !os.SameFile(st, now) || st.Size() != now.Size() || !st.ModTime().Equal(now.ModTime()) {
			return fmt.Errorf("%s changed during apply", p)
		}
		err = root.Rename(tmp, p)
	}
	if err == nil {
		if conflict {
			out.Conflicts = append(out.Conflicts, p)
		} else {
			out.Files++
		}
	}
	return err
}

// Zip writes a downloadable ZIP of verified cloud changes: changed/added files under files/,
// deleted paths in deleted.txt (when any), and a unified diff in changes.patch.
func Zip(w io.Writer, original, changes io.Reader, l Limits) error {
	return ZipAll(w, original, changes, nil, l)
}

// ZipAll is Zip plus saved workspace files under workspace/. original and changes are nil when
// only workspace files were saved.
func ZipAll(w io.Writer, original, changes, workspace io.Reader, l Limits) error {
	zw := zip.NewWriter(w)
	if original != nil && changes != nil {
		if err := zipChanges(zw, original, changes, l); err != nil {
			return err
		}
	}
	if err := ZipWorkspace(zw, workspace, l); err != nil {
		return err
	}
	return zw.Close()
}

// ZipWorkspace adds saved workspace files to zw under workspace/ (nil = none).
func ZipWorkspace(zw *zip.Writer, workspace io.Reader, l Limits) error {
	if workspace == nil {
		return nil
	}
	_, err := unpack(workspace, l, true, nil, zipEntry(zw, "workspace/"))
	return err
}

// ZipStream is Zip: it never holds the input archives in memory.
func ZipStream(w io.Writer, original, changes io.Reader, l Limits) error {
	return Zip(w, original, changes, l)
}

// WorkspacePatch writes saved workspace files as a unified diff that adds them.
func WorkspacePatch(w io.Writer, workspace io.Reader, l Limits) error {
	empty, err := EmptyArchive()
	if err != nil {
		return err
	}
	return Patch(w, bytes.NewReader(empty), workspace, l)
}
