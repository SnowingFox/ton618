package cloudsync

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const maxPatchFileBytes = 2 << 20 // 2 MiB per file for text diff; larger files emit a binary/size notice

// spoolToSeeker returns an io.ReadSeeker for r without holding large archives in RAM.
func spoolToSeeker(r io.Reader, limit int64) (io.ReadSeeker, func(), error) {
	if rs, ok := r.(io.ReadSeeker); ok {
		return rs, func() {}, nil
	}
	f, err := os.CreateTemp("", "cloud-spool-*")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(f.Name())
	}
	if _, err := io.Copy(f, io.LimitReader(r, limit)); err != nil {
		cleanup()
		return nil, nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, nil, err
	}
	return f, cleanup, nil
}

// Patch writes a unified diff comparing original against changes (validated against original's manifest).
func Patch(w io.Writer, original, changes io.Reader, l Limits) error {
	l = l.Normalized()
	origRS, closeOrig, err := spoolToSeeker(original, l.WireLimit()+maxManifest)
	if err != nil {
		return err
	}
	defer closeOrig()
	chgRS, closeChg, err := spoolToSeeker(changes, l.WireLimit()+maxManifest)
	if err != nil {
		return err
	}
	defer closeChg()

	// Pass 1: validate original manifest.
	base, err := unpack(origRS, l, false, nil, discard)
	if err != nil {
		return err
	}

	// Pass 2: validate changes against base and stage changed files to a temp root.
	tmp, err := os.MkdirTemp("", "cloud-patch-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	chgRoot, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer chgRoot.Close()

	touched := map[string]entry{}
	chgManifest, err := unpack(chgRS, l, true, base, func(e entry, r io.Reader) error {
		touched[e.Path] = e
		if r == nil {
			return nil
		}
		if e.Size > maxPatchFileBytes {
			_, err := io.Copy(io.Discard, r)
			return err
		}
		return extract(chgRoot)(e, r)
	})
	if err != nil {
		return err
	}

	// Pass 3: extract only the baseline versions of touched paths (bounded by maxPatchFileBytes).
	if _, err := origRS.Seek(0, io.SeekStart); err != nil {
		return err
	}
	origTmp, err := os.MkdirTemp("", "cloud-patch-orig-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(origTmp)
	origRoot, err := os.OpenRoot(origTmp)
	if err != nil {
		return err
	}
	defer origRoot.Close()

	origOversize := map[string]bool{}
	_, err = unpack(origRS, l, false, nil, func(e entry, r io.Reader) error {
		if _, ok := touched[e.Path]; !ok || r == nil {
			return discard(e, r)
		}
		if e.Size > maxPatchFileBytes {
			origOversize[e.Path] = true
			return discard(e, r)
		}
		return extract(origRoot)(e, r)
	})
	if err != nil {
		return err
	}

	for _, e := range chgManifest {
		var oldBytes, newBytes []byte
		isAdd := e.Before == nil
		isDel := e.Hash == ""
		if !isAdd && !origOversize[e.Path] {
			oldBytes, _ = origRoot.ReadFile(e.Path)
		}
		if !isDel && e.Size <= maxPatchFileBytes {
			newBytes, _ = chgRoot.ReadFile(e.Path)
		}
		writeUnifiedDiff(w, e, isAdd, isDel, origOversize[e.Path] || e.Size > maxPatchFileBytes, oldBytes, newBytes)
	}
	return nil
}

// ZipStream writes a downloadable ZIP (changed files under files/, deleted.txt, changes.patch)
// without holding the input archives in memory.
func ZipStream(w io.Writer, original, changes io.Reader, l Limits) error {
	l = l.Normalized()
	origRS, closeOrig, err := spoolToSeeker(original, l.WireLimit()+maxManifest)
	if err != nil {
		return err
	}
	defer closeOrig()
	chgRS, closeChg, err := spoolToSeeker(changes, l.WireLimit()+maxManifest)
	if err != nil {
		return err
	}
	defer closeChg()

	base, err := unpack(origRS, l, false, nil, discard)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	var deleted bytes.Buffer
	_, err = unpack(chgRS, l, true, base, func(e entry, r io.Reader) error {
		if r == nil {
			fmt.Fprintln(&deleted, e.Path)
			return nil
		}
		h := &zip.FileHeader{Name: "files/" + e.Path, Method: zip.Deflate}
		h.SetMode(mode(e))
		f, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		return err
	})
	if err != nil {
		return err
	}
	if deleted.Len() != 0 {
		f, err := zw.Create("deleted.txt")
		if err != nil {
			return err
		}
		if _, err = io.Copy(f, strings.NewReader(deleted.String())); err != nil {
			return err
		}
	}
	if _, err := origRS.Seek(0, io.SeekStart); err == nil {
		if _, err := chgRS.Seek(0, io.SeekStart); err == nil {
			var patchBuf bytes.Buffer
			if perr := Patch(&patchBuf, origRS, chgRS, l); perr == nil && patchBuf.Len() > 0 {
				f, err := zw.Create("changes.patch")
				if err != nil {
					return err
				}
				if _, err = io.Copy(f, &patchBuf); err != nil {
					return err
				}
			}
		}
	}
	return zw.Close()
}

// GitBundlePatch extracts a unified diff from a saved git overlay bundle (work tree vs base).
func GitBundlePatch(ctx context.Context, bundleReader io.Reader, baseSHA string, l Limits) ([]byte, error) {
	l = l.Normalized()
	tmp, err := os.MkdirTemp("", "cloud-gitpatch-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	bf := filepath.Join(tmp, "overlay.bundle")
	f, err := os.OpenFile(bf, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	_, copyErr := io.Copy(f, io.LimitReader(bundleReader, l.WireLimit()))
	closeErr := f.Close()
	if err := firstErr(copyErr, closeErr); err != nil {
		return nil, err
	}
	repoDir := filepath.Join(tmp, "repo.git")
	g := git{ctx: ctx, dir: tmp}
	if _, err := g.cmd("init", "-q", "--bare", "--template=", repoDir); err != nil {
		return nil, err
	}
	rg := git{ctx: ctx, dir: repoDir}
	if _, err := rg.cmd("fetch", "--no-tags", bf, overlayRef); err != nil {
		return nil, err
	}
	work, err := rg.cmd("rev-parse", "FETCH_HEAD")
	if err != nil {
		return nil, err
	}
	if baseSHA != "" {
		if out, err := rg.cmd("diff", "--binary", baseSHA, work); err == nil {
			return []byte(out + "\n"), nil
		}
	}
	out, err := rg.cmd("diff-tree", "--root", "-p", "--binary", work)
	if err != nil {
		return nil, err
	}
	return []byte(out + "\n"), nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func looksBinary(b []byte) bool {
	n := min(len(b), 8192)
	return bytes.IndexByte(b[:n], 0) >= 0
}

func writeUnifiedDiff(w io.Writer, e entry, isAdd, isDel, oversize bool, oldB, newB []byte) {
	fmt.Fprintf(w, "diff --git a/%s b/%s\n", e.Path, e.Path)
	oldMode, newMode := "100644", "100644"
	if e.Before != nil && e.Before.Exec {
		oldMode = "100755"
	}
	if e.Exec {
		newMode = "100755"
	}
	switch {
	case isAdd:
		fmt.Fprintf(w, "new file mode %s\n", newMode)
	case isDel:
		fmt.Fprintf(w, "deleted file mode %s\n", oldMode)
	case oldMode != newMode:
		fmt.Fprintf(w, "old mode %s\nnew mode %s\n", oldMode, newMode)
	}
	if oversize || looksBinary(oldB) || looksBinary(newB) {
		if isAdd {
			fmt.Fprintf(w, "Binary files /dev/null and b/%s differ\n", e.Path)
		} else if isDel {
			fmt.Fprintf(w, "Binary files a/%s and /dev/null differ\n", e.Path)
		} else {
			fmt.Fprintf(w, "Binary files a/%s and b/%s differ\n", e.Path, e.Path)
		}
		return
	}
	if bytes.Equal(oldB, newB) {
		return
	}
	if isAdd {
		fmt.Fprintf(w, "--- /dev/null\n+++ b/%s\n", e.Path)
	} else if isDel {
		fmt.Fprintf(w, "--- a/%s\n+++ /dev/null\n", e.Path)
	} else {
		fmt.Fprintf(w, "--- a/%s\n+++ b/%s\n", e.Path, e.Path)
	}
	oldLines, oldNoNL := splitLines(string(oldB))
	newLines, newNoNL := splitLines(string(newB))
	ops := diffLines(oldLines, newLines)
	emitHunks(w, ops, oldLines, newLines, oldNoNL, newNoNL)
}

func splitLines(s string) ([]string, bool) {
	if s == "" {
		return nil, false
	}
	noNL := !strings.HasSuffix(s, "\n")
	if !noNL {
		s = s[:len(s)-1]
	}
	return strings.Split(s, "\n"), noNL
}

type diffOp struct {
	kind byte // ' ', '-', '+'
	oldI int
	newI int
}

// diffLines computes a minimal line edit script (LCS for normal files, fallback full replace for huge line counts).
func diffLines(a, b []string) []diffOp {
	n, m := len(a), len(b)
	// Bound DP table to ~4M cells (~16 MB) so huge text files never exhaust memory.
	if n*m > 4_000_000 {
		ops := make([]diffOp, 0, n+m)
		for i := range n {
			ops = append(ops, diffOp{kind: '-', oldI: i})
		}
		for j := range m {
			ops = append(ops, diffOp{kind: '+', newI: j})
		}
		return ops
	}
	dp := make([]int32, (n+1)*(m+1))
	stride := m + 1
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i*stride+j] = dp[(i+1)*stride+(j+1)] + 1
			} else if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
				dp[i*stride+j] = dp[(i+1)*stride+j]
			} else {
				dp[i*stride+j] = dp[i*stride+(j+1)]
			}
		}
	}
	ops := make([]diffOp, 0, n+m)
	i, j := 0, 0
	for i < n && j < m {
		if a[i] == b[j] {
			ops = append(ops, diffOp{kind: ' ', oldI: i, newI: j})
			i++
			j++
		} else if dp[(i+1)*stride+j] >= dp[i*stride+(j+1)] {
			ops = append(ops, diffOp{kind: '-', oldI: i})
			i++
		} else {
			ops = append(ops, diffOp{kind: '+', newI: j})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{kind: '-', oldI: i})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{kind: '+', newI: j})
	}
	return ops
}

func emitHunks(w io.Writer, ops []diffOp, a, b []string, oldNoNL, newNoNL bool) {
	const ctx = 3
	n := len(ops)
	i := 0
	for i < n {
		for i < n && ops[i].kind == ' ' {
			i++
		}
		if i >= n {
			break
		}
		start := max(0, i-ctx)
		end := i
		for end < n {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			// Check if another change appears within 2*ctx context lines.
			next := end
			for next < n && ops[next].kind == ' ' && next-end < 2*ctx {
				next++
			}
			if next < n && ops[next].kind != ' ' {
				end = next
				continue
			}
			end = min(n, end+ctx)
			break
		}
		oldStart, newStart := 0, 0
		oldCount, newCount := 0, 0
		for k := start; k < end; k++ {
			op := ops[k]
			switch op.kind {
			case ' ':
				if oldCount == 0 {
					oldStart = op.oldI + 1
				}
				if newCount == 0 {
					newStart = op.newI + 1
				}
				oldCount++
				newCount++
			case '-':
				if oldCount == 0 {
					oldStart = op.oldI + 1
				}
				oldCount++
			case '+':
				if newCount == 0 {
					newStart = op.newI + 1
				}
				newCount++
			}
		}
		if oldCount == 0 {
			oldStart = 0
		}
		if newCount == 0 {
			newStart = 0
		}
		fmt.Fprintf(w, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := start; k < end; k++ {
			op := ops[k]
			switch op.kind {
			case ' ':
				fmt.Fprintf(w, " %s\n", a[op.oldI])
			case '-':
				fmt.Fprintf(w, "-%s\n", a[op.oldI])
				if oldNoNL && op.oldI == len(a)-1 {
					fmt.Fprintln(w, `\ No newline at end of file`)
				}
			case '+':
				fmt.Fprintf(w, "+%s\n", b[op.newI])
				if newNoNL && op.newI == len(b)-1 {
					fmt.Fprintln(w, `\ No newline at end of file`)
				}
			}
		}
		i = end
	}
}
