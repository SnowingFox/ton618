// Package checkpoint implements portable checkpoints (docs/machines/PLAN.md "Portable
// checkpoint"): a bash script embedded here runs inside the machine through ExecStream and
// streams a tar of the workspace state (branch, unpushed commits as a git bundle, staged and
// unstaged binary diffs, untracked non-ignored files up to 2 MB, the Claude session
// directory and every other non-repository workspace file). The server stores every file as a content-addressed blob
// and writes a JSON manifest at checkpoints/<machineId>/<checkpointId>.json. Restore streams
// the reverse tar into the restore script on a fresh instance after clone/prebuild.
package checkpoint

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

// ManifestVersion is the manifest format version.
const ManifestVersion = 1

// Limits bound what a checkpoint may carry (Capy: untracked files ≤ 2 MB each).
type Limits struct {
	MaxFileBytes   int64 // untracked / scratch file (larger ones are listed as skipped)
	MaxClaudeBytes int64 // whole Claude session directory
	MaxTotalBytes  int64 // whole checkpoint
}

// DefaultLimits: 2 MB per file, 64 MB of Claude sessions, 512 MB in total.
func DefaultLimits() Limits {
	return Limits{MaxFileBytes: 2 << 20, MaxClaudeBytes: 64 << 20, MaxTotalBytes: 512 << 20}
}

// Manifest describes one portable checkpoint.
type Manifest struct {
	Version    int         `json:"version"`
	MachineID  string      `json:"machineId"`
	Generation int64       `json:"generation"`
	CreatedAt  time.Time   `json:"createdAt"`
	Workspace  string      `json:"workspace"`
	Repos      []RepoState `json:"repos"`
	Claude     FileSet     `json:"claude"`
	Scratch    FileSet     `json:"scratch"`
}

// RepoState is one git checkout (a main clone or a linked worktree).
type RepoState struct {
	Path              string        `json:"path"`
	Kind              string        `json:"kind"` // main | worktree
	WorktreeOf        string        `json:"worktreeOf,omitempty"`
	Head              string        `json:"head"`
	Branch            string        `json:"branch"`
	Remote            string        `json:"remote"`
	Upstream          string        `json:"upstream"`
	Refs              []Ref         `json:"refs,omitempty"`
	BundleBlob        string        `json:"bundleBlob,omitempty"`
	BundleSize        int64         `json:"bundleSize,omitempty"`
	StagedPatchBlob   string        `json:"stagedPatchBlob,omitempty"`
	StagedPatchSize   int64         `json:"stagedPatchSize,omitempty"`
	UnstagedPatchBlob string        `json:"unstagedPatchBlob,omitempty"`
	UnstagedPatchSize int64         `json:"unstagedPatchSize,omitempty"`
	Untracked         []FileEntry   `json:"untracked"`
	Skipped           []SkippedFile `json:"skipped"`
}

// Ref is a local branch head.
type Ref struct {
	Name string `json:"name"`
	SHA  string `json:"sha"`
}

// FileEntry is one stored file. Path is relative to the checkout (untracked) or to the
// workspace (claude, scratch). Symlinks carry Link and no blob.
type FileEntry struct {
	Path string `json:"path"`
	Mode int64  `json:"mode"`
	Blob string `json:"blob,omitempty"`
	Size int64  `json:"size"`
	Link string `json:"link,omitempty"`
}

// SkippedFile is a file left behind (over the size limit).
type SkippedFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Reason string `json:"reason"`
}

// FileSet is a group of workspace files.
type FileSet struct {
	Files   []FileEntry   `json:"files"`
	Skipped []SkippedFile `json:"skipped,omitempty"`
}

// Stats summarises a manifest.
type Stats struct {
	SizeBytes int64
	FileCount int
}

// Stats returns the stored bytes (files, bundles, patches) and the number of files.
func (m Manifest) Stats() Stats {
	var st Stats
	add := func(files []FileEntry) {
		for _, f := range files {
			st.SizeBytes += f.Size
			st.FileCount++
		}
	}
	for _, r := range m.Repos {
		add(r.Untracked)
		st.SizeBytes += r.BundleSize
		st.SizeBytes += r.StagedPatchSize + r.UnstagedPatchSize
	}
	add(m.Claude.Files)
	add(m.Scratch.Files)
	return st
}

// ContentHash identifies a checkpoint's content: the manifest without timestamps, machine
// identity or generation, so an unchanged workspace hashes the same across captures.
func ContentHash(m Manifest) string {
	m.CreatedAt = time.Time{}
	m.Generation = 0
	m.MachineID = ""
	b, _ := json.Marshal(m)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ManifestKey is where a checkpoint's manifest is stored.
func ManifestKey(machineID, checkpointID string) string {
	return "checkpoints/" + machineID + "/" + checkpointID + ".json"
}

// --- capture tar → manifest --------------------------------------------------------------

// ParseError is a malformed capture stream.
type ParseError struct{ Msg string }

func (e *ParseError) Error() string { return "checkpoint stream: " + e.Msg }

const maxMetaBytes = 1 << 20

type repoMeta struct {
	idx    int
	fields map[string]string
	blobs  map[string]storedBlob
}

type storedBlob struct {
	hash string
	size int64
}

// ParseCaptureTar reads the capture script's tar stream, stores every file and git artifact
// as a content-addressed blob in store and returns the manifest (MachineID, Generation and
// CreatedAt are left for the caller).
func ParseCaptureTar(ctx context.Context, r io.Reader, store blobstore.Store, workspace string, lim Limits) (Manifest, error) {
	ws := strings.TrimRight(workspace, "/")
	if ws == "" {
		ws = "/workspace"
	}
	wsPrefix := strings.TrimPrefix(ws, "/") + "/"
	tr := tar.NewReader(r)
	repos := map[int]*repoMeta{}
	var scratchSkipped string
	var version string
	type wsFile struct {
		rel string // relative to the workspace
		FileEntry
	}
	var files []wsFile
	var total int64

	for {
		if err := ctx.Err(); err != nil {
			return Manifest{}, err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, &ParseError{Msg: err.Error()}
		}
		if hasDotDot(hdr.Name) {
			return Manifest{}, &ParseError{Msg: fmt.Sprintf("unsafe entry %q", hdr.Name)}
		}
		name := strings.TrimPrefix(path.Clean("/"+hdr.Name), "/")
		switch {
		case name == "cp" || name == "cp/repos" || (hdr.Typeflag == tar.TypeDir && strings.HasPrefix(name, "cp/")):
			continue
		case name == "cp/version":
			b, err := readSmall(tr)
			if err != nil {
				return Manifest{}, err
			}
			version = strings.TrimSpace(string(b))
		case name == "cp/scratch.skipped":
			b, err := readSmall(tr)
			if err != nil {
				return Manifest{}, err
			}
			scratchSkipped = string(b)
		case strings.HasPrefix(name, "cp/repos/"):
			rest := strings.TrimPrefix(name, "cp/repos/")
			idxStr, field, ok := strings.Cut(rest, "/")
			if !ok || strings.Contains(field, "/") {
				return Manifest{}, &ParseError{Msg: fmt.Sprintf("unexpected entry %q", name)}
			}
			idx, err := strconv.Atoi(idxStr)
			if err != nil || idx < 0 || idx > 10000 {
				return Manifest{}, &ParseError{Msg: fmt.Sprintf("bad repo index in %q", name)}
			}
			rm := repos[idx]
			if rm == nil {
				rm = &repoMeta{idx: idx, fields: map[string]string{}, blobs: map[string]storedBlob{}}
				repos[idx] = rm
			}
			switch field {
			case "bundle", "staged.patch", "unstaged.patch":
				total += hdr.Size
				if lim.MaxTotalBytes > 0 && total > lim.MaxTotalBytes {
					return Manifest{}, fmt.Errorf("checkpoint exceeds %d MB", lim.MaxTotalBytes>>20)
				}
				h, n, err := PutStream(ctx, store, tr)
				if err != nil {
					return Manifest{}, fmt.Errorf("store %s: %w", name, err)
				}
				rm.blobs[field] = storedBlob{hash: h, size: n}
			default:
				b, err := readSmall(tr)
				if err != nil {
					return Manifest{}, err
				}
				rm.fields[field] = string(b)
			}
		case strings.HasPrefix(name, wsPrefix):
			rel := strings.TrimPrefix(name, wsPrefix)
			if rel == "" {
				continue
			}
			fe := FileEntry{Path: rel, Mode: hdr.Mode & 0o7777}
			switch hdr.Typeflag {
			case tar.TypeSymlink:
				fe.Link = hdr.Linkname
			case tar.TypeReg, tar.TypeRegA:
				total += hdr.Size
				if lim.MaxTotalBytes > 0 && total > lim.MaxTotalBytes {
					return Manifest{}, fmt.Errorf("checkpoint exceeds %d MB", lim.MaxTotalBytes>>20)
				}
				h, n, err := PutStream(ctx, store, tr)
				if err != nil {
					return Manifest{}, fmt.Errorf("store %s: %w", rel, err)
				}
				fe.Blob, fe.Size = h, n
			default:
				continue
			}
			files = append(files, wsFile{rel: rel, FileEntry: fe})
		default:
			return Manifest{}, &ParseError{Msg: fmt.Sprintf("unexpected entry %q", name)}
		}
	}
	if version != "1" {
		return Manifest{}, &ParseError{Msg: fmt.Sprintf("unsupported capture format %q", version)}
	}

	m := Manifest{Version: ManifestVersion, Workspace: ws, Repos: []RepoState{}, Claude: FileSet{Files: []FileEntry{}}, Scratch: FileSet{Files: []FileEntry{}}}
	idxs := make([]int, 0, len(repos))
	for i := range repos {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for _, i := range idxs {
		rm := repos[i]
		p := path.Clean(rm.fields["path"])
		if !strings.HasPrefix(p, ws+"/") {
			return Manifest{}, &ParseError{Msg: fmt.Sprintf("checkout %q is outside %s", p, ws)}
		}
		rs := RepoState{
			Path:       p,
			Kind:       rm.fields["kind"],
			WorktreeOf: rm.fields["worktree_of"],
			Head:       rm.fields["head"],
			Branch:     rm.fields["branch"],
			Remote:     rm.fields["remote"],
			Upstream:   rm.fields["upstream"],
			Untracked:  []FileEntry{},
			Skipped:    parseSkipped(rm.fields["skipped"], p, "untracked file over the size limit"),
		}
		for _, line := range strings.Split(rm.fields["refs"], "\n") {
			sha, ref, ok := strings.Cut(strings.TrimSpace(line), " ")
			if ok && sha != "" && ref != "" {
				rs.Refs = append(rs.Refs, Ref{Name: ref, SHA: sha})
			}
		}
		if b, ok := rm.blobs["bundle"]; ok {
			rs.BundleBlob, rs.BundleSize = b.hash, b.size
		}
		if b, ok := rm.blobs["staged.patch"]; ok {
			rs.StagedPatchBlob, rs.StagedPatchSize = b.hash, b.size
		}
		if b, ok := rm.blobs["unstaged.patch"]; ok {
			rs.UnstagedPatchBlob, rs.UnstagedPatchSize = b.hash, b.size
		}
		m.Repos = append(m.Repos, rs)
	}

	// Assign workspace files: the deepest checkout containing them, else Claude / scratch.
	claudePrefix := ".ton618/claude/"
	for _, f := range files {
		abs := ws + "/" + f.rel
		best := -1
		for i, r := range m.Repos {
			if strings.HasPrefix(abs, r.Path+"/") && (best < 0 || len(r.Path) > len(m.Repos[best].Path)) {
				best = i
			}
		}
		switch {
		case best >= 0:
			fe := f.FileEntry
			fe.Path = strings.TrimPrefix(abs, m.Repos[best].Path+"/")
			m.Repos[best].Untracked = append(m.Repos[best].Untracked, fe)
		case strings.HasPrefix(f.rel, claudePrefix):
			m.Claude.Files = append(m.Claude.Files, f.FileEntry)
		default:
			m.Scratch.Files = append(m.Scratch.Files, f.FileEntry)
		}
	}
	m.Scratch.Skipped = parseSkipped(scratchSkipped, "", "scratch file over the size limit")
	var claudeTotal int64
	for _, f := range m.Claude.Files {
		claudeTotal += f.Size
	}
	if lim.MaxClaudeBytes > 0 && claudeTotal > lim.MaxClaudeBytes {
		return Manifest{}, fmt.Errorf("the Claude session directory is %d MB, over the %d MB checkpoint limit", (claudeTotal+(1<<20)-1)>>20, lim.MaxClaudeBytes>>20)
	}
	for i := range m.Repos {
		sortFiles(m.Repos[i].Untracked)
	}
	sortFiles(m.Claude.Files)
	sortFiles(m.Scratch.Files)
	return m, nil
}

// hasDotDot reports whether p has a ".." path element.
func hasDotDot(p string) bool {
	for _, el := range strings.Split(p, "/") {
		if el == ".." {
			return true
		}
	}
	return false
}

func sortFiles(fs []FileEntry) {
	sort.Slice(fs, func(i, j int) bool { return fs[i].Path < fs[j].Path })
}

func parseSkipped(raw, base, reason string) []SkippedFile {
	out := []SkippedFile{}
	for _, line := range strings.Split(raw, "\n") {
		sizeStr, p, ok := strings.Cut(line, "\t")
		if !ok || p == "" {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(sizeStr), 10, 64)
		if base != "" {
			p = strings.TrimPrefix(p, base+"/")
		}
		out = append(out, SkippedFile{Path: p, Size: size, Reason: reason})
	}
	return out
}

func readSmall(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxMetaBytes+1))
	if err != nil {
		return nil, &ParseError{Msg: err.Error()}
	}
	if len(b) > maxMetaBytes {
		return nil, &ParseError{Msg: "metadata entry too large"}
	}
	return b, nil
}

// PutStream stores r as a content-addressed blob (spooled through a temp file so large
// bundles never sit in memory) and returns its sha256 and size.
func PutStream(ctx context.Context, store blobstore.Store, r io.Reader) (string, int64, error) {
	tmp, err := os.CreateTemp("", "ton618-blob-*")
	if err != nil {
		return "", 0, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), r)
	if err != nil {
		return "", 0, err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	key := blobstore.BlobKey(sum)
	if ok, err := store.Exists(ctx, key); err == nil && ok {
		return sum, n, nil
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return "", 0, err
	}
	if _, err := store.Put(ctx, key, tmp); err != nil {
		return "", 0, err
	}
	return sum, n, nil
}

// --- manifest → restore tar --------------------------------------------------------------

// WriteRestoreTar writes the tar the restore script reads: per-checkout metadata and git
// artifacts under cp/repos/<i>/ (main checkouts first) and every file under files/<path
// relative to the workspace>.
func WriteRestoreTar(ctx context.Context, w io.Writer, m Manifest, store blobstore.Store) error {
	ws := strings.TrimRight(m.Workspace, "/")
	if ws == "" {
		ws = "/workspace"
	}
	tw := tar.NewWriter(w)
	now := time.Now().UTC()
	writeBytes := func(name string, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(b)), ModTime: now, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	writeBlob := func(name, hash string, mode int64) error {
		rc, err := store.Get(ctx, blobstore.BlobKey(hash))
		if err != nil {
			return fmt.Errorf("blob %s for %s: %w", hash, name, err)
		}
		defer rc.Close()
		// Blobs are spooled to learn the size without trusting the manifest.
		tmp, err := os.CreateTemp("", "ton618-restore-*")
		if err != nil {
			return err
		}
		defer func() {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}()
		hasher := sha256.New()
		n, err := io.Copy(io.MultiWriter(tmp, hasher), rc)
		if err != nil {
			return err
		}
		if got := hex.EncodeToString(hasher.Sum(nil)); got != hash {
			return fmt.Errorf("blob %s for %s is corrupt (sha256 %s)", hash, name, got)
		}
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if mode == 0 {
			mode = 0o644
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: n, ModTime: now, Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err = io.Copy(tw, tmp)
		return err
	}
	writeFile := func(rel string, f FileEntry) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		clean := path.Clean("/" + rel)
		if hasDotDot(rel) || clean == "/" {
			return fmt.Errorf("unsafe file path %q", rel)
		}
		name := "files" + clean
		if f.Link != "" {
			return tw.WriteHeader(&tar.Header{Name: name, Mode: 0o777, Linkname: f.Link, ModTime: now, Typeflag: tar.TypeSymlink})
		}
		return writeBlob(name, f.Blob, f.Mode)
	}

	if err := writeBytes("cp/version", []byte("1")); err != nil {
		return err
	}
	ordered := make([]RepoState, 0, len(m.Repos))
	for _, r := range m.Repos {
		if r.Kind != "worktree" {
			ordered = append(ordered, r)
		}
	}
	for _, r := range m.Repos {
		if r.Kind == "worktree" {
			ordered = append(ordered, r)
		}
	}
	for i, r := range ordered {
		dir := fmt.Sprintf("cp/repos/%d/", i)
		kind := r.Kind
		if kind == "" {
			kind = "main"
		}
		var refs strings.Builder
		for _, ref := range r.Refs {
			refs.WriteString(ref.SHA + " " + ref.Name + "\n")
		}
		for _, f := range []struct{ name, val string }{
			{"path", r.Path}, {"kind", kind}, {"worktree_of", r.WorktreeOf}, {"head", r.Head},
			{"branch", r.Branch}, {"remote", r.Remote}, {"upstream", r.Upstream}, {"refs", refs.String()},
		} {
			if err := writeBytes(dir+f.name, []byte(f.val)); err != nil {
				return err
			}
		}
		for _, b := range []struct{ name, hash string }{
			{"bundle", r.BundleBlob}, {"staged.patch", r.StagedPatchBlob}, {"unstaged.patch", r.UnstagedPatchBlob},
		} {
			if b.hash == "" {
				continue
			}
			if err := writeBlob(dir+b.name, b.hash, 0o644); err != nil {
				return err
			}
		}
	}
	for _, r := range ordered {
		if !strings.HasPrefix(r.Path, ws+"/") {
			return fmt.Errorf("checkout %q is outside %s", r.Path, ws)
		}
		relRepo := strings.TrimPrefix(r.Path, ws+"/")
		for _, f := range r.Untracked {
			if err := writeFile(relRepo+"/"+f.Path, f); err != nil {
				return err
			}
		}
	}
	for _, f := range m.Claude.Files {
		if err := writeFile(f.Path, f); err != nil {
			return err
		}
	}
	for _, f := range m.Scratch.Files {
		if err := writeFile(f.Path, f); err != nil {
			return err
		}
	}
	return tw.Close()
}
