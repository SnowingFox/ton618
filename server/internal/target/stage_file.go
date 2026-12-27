package target

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// ErrSymlinkRejected is returned when a staging path or any of its managed parent directories
// is a symbolic link or owned by another user (YM-255-1).
var ErrSymlinkRejected = errors.New("symlinks or untrusted directories are not allowed in staging path")

// IsHostLocal reports whether t executes directly on this server process's local OS filesystem.
// Remote daemon nodes (Cloud sandboxes, Workstreams, paired remote devices) report Kind() == "local"
// because their daemon runs locally on the remote host; callers that materialize files MUST use
// IsHostLocal rather than comparing t.Kind() == "local" (TON-265).
func IsHostLocal(t ExecutionTarget) bool {
	_, ok := t.(*LocalTarget)
	return ok
}

// WriteFileStream materializes the contents of r at dir/fileName on tgt with 0700 directory
// permissions and 0600 file permissions, walking managed components under /tmp (or os.TempDir())
// without following symlinks. Callers with an explicit trusted base directory and managed
// subdirectories should prefer WriteFileStreamUnder.
func WriteFileStream(ctx context.Context, tgt ExecutionTarget, dir, fileName string, r io.Reader) (string, error) {
	baseDir, subDirs, err := splitStagePath(dir)
	if err != nil {
		return "", err
	}
	return WriteFileStreamUnder(ctx, tgt, baseDir, subDirs, fileName, r)
}

// WriteFileStreamUnder materializes the contents of r at baseDir/subDirs.../fileName on tgt
// with 0700 directory permissions and 0600 file permissions, avoiding server /tmp writes when tgt
// is remote. Every managed component in subDirs is created and verified one step at a time using
// no-follow semantics (os.Root + O_NOFOLLOW + UID verification locally; python3 -I O_NOFOLLOW
// with a component-by-component POSIX sh fallback remotely) so pre-created symlinks on any parent
// directory can never redirect writes outside baseDir (TON-265 / YM-255-1).
func WriteFileStreamUnder(ctx context.Context, tgt ExecutionTarget, baseDir string, subDirs []string, fileName string, r io.Reader) (string, error) {
	if tgt == nil {
		return "", errors.New("execution target is required")
	}
	cleanBase, cleanSubs, err := validateStageComponents(baseDir, subDirs)
	if err != nil {
		return "", err
	}
	cleanName, err := cleanStageFileName(fileName)
	if err != nil {
		return "", err
	}
	if IsHostLocal(tgt) {
		return localWriteFileStreamUnder(cleanBase, cleanSubs, cleanName, r)
	}
	return remoteWriteFileStreamUnder(ctx, tgt, cleanBase, cleanSubs, cleanName, r)
}

func localWriteFileStreamUnder(cleanBase string, cleanSubs []string, cleanName string, r io.Reader) (string, error) {
	stageRoot, err := openOrCreateLocalStageRoot(cleanBase, cleanSubs, true)
	if err != nil {
		return "", err
	}
	defer func() { _ = stageRoot.Close() }()

	if dstFI, lerr := stageRoot.Lstat(cleanName); lerr == nil && dstFI.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: %s", ErrSymlinkRejected, cleanName)
	}

	tmpName := ".ton618-stage-" + stageNonce()
	tmpFile, err := stageRoot.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return "", fmt.Errorf("%w: %s", ErrSymlinkRejected, tmpName)
		}
		return "", fmt.Errorf("create local staging temp file: %w", err)
	}
	_, copyErr := io.Copy(tmpFile, r)
	closeErr := tmpFile.Close()
	if copyErr != nil || closeErr != nil {
		_ = stageRoot.Remove(tmpName)
		if copyErr != nil {
			return "", copyErr
		}
		return "", closeErr
	}
	if dstFI, lerr := stageRoot.Lstat(cleanName); lerr == nil && dstFI.Mode()&os.ModeSymlink != 0 {
		_ = stageRoot.Remove(tmpName)
		return "", fmt.Errorf("%w: %s", ErrSymlinkRejected, cleanName)
	}
	if err := stageRoot.Rename(tmpName, cleanName); err != nil {
		_ = stageRoot.Remove(tmpName)
		return "", err
	}
	parts := append([]string{cleanBase}, cleanSubs...)
	parts = append(parts, cleanName)
	return filepath.Join(parts...), nil
}

// openOrCreateLocalStageRoot walks cleanSubs one segment at a time starting from cleanBase,
// rejecting symlinks (both absolute and relative) via Lstat + O_NOFOLLOW + SameFile, verifying
// current-user ownership on the opened directory FD, and enforcing 0700 via fchmod.
func openOrCreateLocalStageRoot(cleanBase string, cleanSubs []string, create bool) (*os.Root, error) {
	curRoot, err := os.OpenRoot(cleanBase)
	if err != nil {
		return nil, fmt.Errorf("open staging base dir: %w", err)
	}
	for _, seg := range cleanSubs {
		nextRoot, err := stepLocalStageDir(curRoot, seg, create)
		if err != nil {
			_ = curRoot.Close()
			return nil, err
		}
		_ = curRoot.Close()
		curRoot = nextRoot
	}
	return curRoot, nil
}

func stepLocalStageDir(parent *os.Root, seg string, create bool) (*os.Root, error) {
	if create {
		if err := parent.Mkdir(seg, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("create local staging dir %q: %w", seg, err)
		}
	}
	fi, err := parent.Lstat(seg)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, seg)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", ErrSymlinkRejected, seg)
	}
	if err := verifyOwnedByCurrentUser(fi, seg); err != nil {
		return nil, err
	}

	// Open via O_NOFOLLOW so even a relative symlink swapped after Lstat fails at the kernel level.
	dirF, err := parent.OpenFile(seg, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, fmt.Errorf("%w: %s", ErrSymlinkRejected, seg)
		}
		return nil, fmt.Errorf("open local staging dir %q: %w", seg, err)
	}
	defer func() { _ = dirF.Close() }()

	dirFI, err := dirF.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat local staging dir %q: %w", seg, err)
	}
	if !dirFI.IsDir() || !os.SameFile(fi, dirFI) {
		return nil, fmt.Errorf("%w: %s changed during open", ErrSymlinkRejected, seg)
	}
	if err := verifyOwnedByCurrentUser(dirFI, seg); err != nil {
		return nil, err
	}
	if create && dirFI.Mode().Perm() != 0o700 {
		// fchmod directly on the verified FD closes the path-based chmod symlink race.
		if err := dirF.Chmod(0o700); err != nil {
			return nil, fmt.Errorf("chmod local staging dir %q: %w", seg, err)
		}
	}

	nextRoot, err := parent.OpenRoot(seg)
	if err != nil {
		return nil, fmt.Errorf("open root %q: %w", seg, err)
	}
	openedFI, err := nextRoot.Stat(".")
	if err != nil || !os.SameFile(dirFI, openedFI) {
		_ = nextRoot.Close()
		if err != nil {
			return nil, fmt.Errorf("verify root %q: %w", seg, err)
		}
		return nil, fmt.Errorf("%w: %s swapped before root open", ErrSymlinkRejected, seg)
	}
	return nextRoot, nil
}

func verifyOwnedByCurrentUser(fi os.FileInfo, label string) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if st.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("%w: %s owned by uid %d (want %d)", ErrSymlinkRejected, label, st.Uid, os.Geteuid())
	}
	return nil
}

func remoteWriteFileStreamUnder(ctx context.Context, tgt ExecutionTarget, cleanBase string, cleanSubs []string, cleanName string, r io.Reader) (string, error) {
	remotePath := path.Join(append(append([]string{cleanBase}, cleanSubs...), cleanName)...)
	cmd := buildRemoteStageScript(cleanBase, cleanSubs, cleanName)

	proc, err := tgt.ExecStream(ctx, ExecRequest{
		Command: "sh",
		Args:    []string{"-c", cmd},
	})
	if err != nil {
		return "", err
	}
	if proc == nil || proc.Stdin == nil {
		return "", fmt.Errorf("target %s does not support streaming stdin", tgt.Kind())
	}

	// Drain stdout and stderr concurrently BEFORE writing stdin so a verbose remote error
	// or unbuffered pipe can never deadlock the copy.
	var (
		wg     sync.WaitGroup
		errBuf bytes.Buffer
	)
	if proc.Stdout != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = io.Copy(io.Discard, proc.Stdout)
			_ = proc.Stdout.Close()
		}()
	}
	if proc.Stderr != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = io.Copy(&errBuf, io.LimitReader(proc.Stderr, 4096))
			_, _ = io.Copy(io.Discard, proc.Stderr)
			_ = proc.Stderr.Close()
		}()
	}

	_, copyErr := io.Copy(proc.Stdin, r)
	closeErr := proc.Stdin.Close()
	if copyErr != nil {
		_ = proc.Cancel()
	}
	waitErr := proc.Wait()
	wg.Wait()

	stderrMsg := strings.TrimSpace(textcut.Whole(errBuf.String()))
	if waitErr != nil {
		if isRemoteSymlinkError(waitErr, stderrMsg) {
			return "", fmt.Errorf("%w: %s", ErrSymlinkRejected, stderrMsg)
		}
		if stderrMsg != "" {
			return "", fmt.Errorf("stage file on target %s: %w: %s", tgt.Kind(), waitErr, stderrMsg)
		}
		return "", fmt.Errorf("stage file on target %s: %w", tgt.Kind(), waitErr)
	}
	if copyErr != nil {
		if stderrMsg != "" {
			return "", fmt.Errorf("stream file to target %s: %w: %s", tgt.Kind(), copyErr, stderrMsg)
		}
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return remotePath, nil
}

const remotePythonStageHelper = `import os, secrets, stat, sys
base, fname, subs = sys.argv[1], sys.argv[2], sys.argv[3:]
uid = os.geteuid()
O_DIR = os.O_RDONLY | getattr(os, "O_DIRECTORY", 0)
O_NOF = getattr(os, "O_NOFOLLOW", 0)
cur = os.open(base, O_DIR)
try:
    for seg in subs:
        try:
            os.mkdir(seg, 0o700, dir_fd=cur)
        except FileExistsError:
            pass
        st = os.lstat(seg, dir_fd=cur)
        if stat.S_ISLNK(st.st_mode) or not stat.S_ISDIR(st.st_mode) or st.st_uid != uid:
            sys.stderr.write("symlink or untrusted staging dir\n")
            sys.exit(42)
        try:
            nxt = os.open(seg, O_DIR | O_NOF, dir_fd=cur)
        except OSError as e:
            sys.stderr.write("symlink or untrusted staging dir: %s\n" % e)
            sys.exit(42)
        try:
            fst = os.fstat(nxt)
            if not stat.S_ISDIR(fst.st_mode) or fst.st_uid != uid:
                sys.stderr.write("symlink or untrusted staging dir\n")
                sys.exit(42)
            if stat.S_IMODE(fst.st_mode) != 0o700:
                os.fchmod(nxt, 0o700)
        except Exception:
            os.close(nxt)
            raise
        os.close(cur)
        cur = nxt
    try:
        dst_st = os.lstat(fname, dir_fd=cur)
        if stat.S_ISLNK(dst_st.st_mode):
            sys.stderr.write("symlink destination\n")
            sys.exit(42)
    except FileNotFoundError:
        pass
    tmp = ".ton618-stage-" + secrets.token_hex(8)
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | O_NOF, 0o600, dir_fd=cur)
    try:
        while True:
            chunk = sys.stdin.buffer.read(65536)
            if not chunk:
                break
            view = memoryview(chunk)
            while view:
                n = os.write(fd, view)
                view = view[n:]
        os.close(fd)
        fd = -1
        os.rename(tmp, fname, src_dir_fd=cur, dst_dir_fd=cur)
    except Exception:
        if fd >= 0:
            os.close(fd)
        try:
            os.unlink(tmp, dir_fd=cur)
        except OSError:
            pass
        raise
finally:
    os.close(cur)
`

func buildRemoteStageScript(cleanBase string, cleanSubs []string, cleanName string) string {
	pyArgs := []string{ShellQuote(cleanBase), ShellQuote(cleanName)}
	for _, s := range cleanSubs {
		pyArgs = append(pyArgs, ShellQuote(s))
	}
	pyCmd := "python3 -I -c " + ShellQuote(remotePythonStageHelper) + " " + strings.Join(pyArgs, " ")
	posixCmd := buildRemotePOSIXStageScript(cleanBase, cleanSubs, cleanName)
	return "if command -v python3 >/dev/null 2>&1; then\nexec " + pyCmd + "\nfi\n" + posixCmd
}

func buildRemotePOSIXStageScript(cleanBase string, cleanSubs []string, cleanName string) string {
	quotedSubs := make([]string, len(cleanSubs))
	for i, s := range cleanSubs {
		quotedSubs[i] = ShellQuote(s)
	}
	subList := strings.Join(quotedSubs, " ")
	qBase := ShellQuote(cleanBase)
	qName := ShellQuote(cleanName)
	return strings.Join([]string{
		"set -e",
		"umask 077",
		"cur=" + qBase,
		"for comp in " + subList + "; do",
		`  next="$cur/$comp"`,
		`  if [ -L "$next" ]; then printf 'symlink\n' >&2; exit 42; fi`,
		`  if [ ! -e "$next" ]; then mkdir -m 700 "$next" 2>/dev/null || true; fi`,
		`  if [ -L "$next" ] || [ ! -d "$next" ] || [ ! -O "$next" ]; then printf 'symlink or untrusted staging dir: %s\n' "$next" >&2; exit 42; fi`,
		`  chmod 700 "$next"`,
		`  cur="$next"`,
		"done",
		`dst="$cur/"` + qName,
		`if [ -L "$dst" ]; then printf 'symlink destination\n' >&2; exit 42; fi`,
		`tmp="$cur/.ton618-stage-$$.` + stageNonce() + `"`,
		`trap 'rm -f "$tmp"' EXIT INT TERM`,
		`if [ -L "$tmp" ] || [ -e "$tmp" ]; then printf 'symlink temp\n' >&2; exit 42; fi`,
		`( set -C; cat > "$tmp" )`,
		"chk=" + qBase,
		"for comp in " + subList + "; do",
		`  chk="$chk/$comp"`,
		`  if [ -L "$chk" ] || [ ! -d "$chk" ] || [ ! -O "$chk" ]; then printf 'symlink or untrusted staging dir: %s\n' "$chk" >&2; exit 42; fi`,
		"done",
		`if [ -L "$dst" ]; then printf 'symlink destination\n' >&2; exit 42; fi`,
		`mv -f "$tmp" "$dst"`,
		`trap - EXIT INT TERM`,
	}, "\n")
}

func isRemoteSymlinkError(waitErr error, stderrMsg string) bool {
	if strings.Contains(stderrMsg, "symlink") || strings.Contains(stderrMsg, "untrusted staging dir") {
		return true
	}
	var exitErr interface{ ExitCode() int }
	return errors.As(waitErr, &exitErr) && exitErr.ExitCode() == 42
}

// RemoveDir removes a staged temporary directory on tgt (and optionally prunes pruneParent if empty),
// walking managed components without following symlinks.
func RemoveDir(ctx context.Context, tgt ExecutionTarget, dir, pruneParent string) error {
	baseDir, subDirs, err := splitStagePath(dir)
	if err != nil {
		return err
	}
	prune := strings.TrimSpace(pruneParent) != "" && len(subDirs) >= 2
	return RemoveDirUnder(ctx, tgt, baseDir, subDirs, prune)
}

// RemoveDirUnder removes baseDir/subDirs... on tgt (and optionally prunes the immediate parent
// directory in subDirs when empty), rejecting symlinks at every managed component so cleanup can
// never delete outside baseDir (YM-255-1).
func RemoveDirUnder(ctx context.Context, tgt ExecutionTarget, baseDir string, subDirs []string, pruneParent bool) error {
	if tgt == nil {
		return nil
	}
	cleanBase, cleanSubs, err := validateStageComponents(baseDir, subDirs)
	if err != nil {
		return err
	}
	if IsHostLocal(tgt) {
		return localRemoveDirUnder(cleanBase, cleanSubs, pruneParent)
	}
	return remoteRemoveDirUnder(ctx, tgt, cleanBase, cleanSubs, pruneParent)
}

func localRemoveDirUnder(cleanBase string, cleanSubs []string, pruneParent bool) error {
	leaf := cleanSubs[len(cleanSubs)-1]
	ancestors := cleanSubs[:len(cleanSubs)-1]

	var (
		grandParent *os.Root
		parent      *os.Root
		err         error
	)
	if len(ancestors) == 0 {
		parent, err = os.OpenRoot(cleanBase)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		defer func() { _ = parent.Close() }()
	} else {
		grandParent, err = openOrCreateLocalStageRoot(cleanBase, ancestors[:len(ancestors)-1], false)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		defer func() { _ = grandParent.Close() }()

		parent, err = stepLocalStageDir(grandParent, ancestors[len(ancestors)-1], false)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		defer func() { _ = parent.Close() }()
	}

	fi, err := parent.Lstat(leaf)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, leaf)
	}
	if err := verifyOwnedByCurrentUser(fi, leaf); err != nil {
		return err
	}
	if err := parent.RemoveAll(leaf); err != nil {
		return err
	}
	if pruneParent && grandParent != nil && len(ancestors) > 0 {
		_ = grandParent.Remove(ancestors[len(ancestors)-1])
	}
	return nil
}

func remoteRemoveDirUnder(ctx context.Context, tgt ExecutionTarget, cleanBase string, cleanSubs []string, pruneParent bool) error {
	quotedSubs := make([]string, len(cleanSubs))
	for i, s := range cleanSubs {
		quotedSubs[i] = ShellQuote(s)
	}
	lines := []string{
		"set -e",
		"cur=" + ShellQuote(cleanBase),
		"prev=''",
		"for comp in " + strings.Join(quotedSubs, " ") + "; do",
		`  next="$cur/$comp"`,
		`  if [ -L "$next" ]; then printf 'symlink\n' >&2; exit 42; fi`,
		`  if [ ! -e "$next" ]; then exit 0; fi`,
		`  if [ ! -d "$next" ] || [ ! -O "$next" ]; then printf 'untrusted staging dir: %s\n' "$next" >&2; exit 42; fi`,
		`  prev="$cur"`,
		`  cur="$next"`,
		"done",
		`rm -rf -- "$cur"`,
	}
	if pruneParent && len(cleanSubs) >= 2 {
		lines = append(lines, `if [ -n "$prev" ] && [ ! -L "$prev" ] && [ -d "$prev" ] && [ -O "$prev" ]; then rmdir -- "$prev" 2>/dev/null || true; fi`)
	}
	res, err := tgt.ExecOnce(ctx, ExecRequest{
		Command: strings.Join(lines, "\n"),
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return err
	}
	if res != nil && res.ExitCode == 42 {
		return fmt.Errorf("%w: %s", ErrSymlinkRejected, strings.TrimSpace(res.Stderr))
	}
	if res != nil && res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", res.ExitCode)
		}
		return fmt.Errorf("remove staged dir %s: %s", path.Join(append([]string{cleanBase}, cleanSubs...)...), msg)
	}
	return nil
}

func validateStageComponents(baseDir string, subDirs []string) (string, []string, error) {
	cleanBase, err := cleanStageDir(baseDir)
	if err != nil {
		return "", nil, err
	}
	if len(subDirs) == 0 {
		return "", nil, errors.New("at least one staging subdirectory is required")
	}
	cleanSubs := make([]string, len(subDirs))
	for i, seg := range subDirs {
		c, err := cleanStageFileName(seg)
		if err != nil {
			return "", nil, fmt.Errorf("invalid staging dir component %q: %w", seg, err)
		}
		cleanSubs[i] = c
	}
	return cleanBase, cleanSubs, nil
}

func splitStagePath(dir string) (string, []string, error) {
	cleanDir, err := cleanStageDir(dir)
	if err != nil {
		return "", nil, err
	}
	for _, base := range []string{strings.TrimRight(os.TempDir(), "/"), "/tmp"} {
		if base == "" || !strings.HasPrefix(base, "/") {
			continue
		}
		if strings.HasPrefix(cleanDir, base+"/") {
			rel := strings.TrimPrefix(cleanDir, base+"/")
			parts := strings.Split(rel, "/")
			return base, parts, nil
		}
	}
	parent := path.Dir(cleanDir)
	leaf := path.Base(cleanDir)
	return parent, []string{leaf}, nil
}

func cleanStageDir(dir string) (string, error) {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if dir == "" || !strings.HasPrefix(dir, "/") || dir == "/" || strings.Contains(dir, "\x00") {
		return "", fmt.Errorf("invalid staging directory %q", dir)
	}
	return dir, nil
}

func cleanStageFileName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", fmt.Errorf("invalid staging file name %q", name)
	}
	return name, nil
}

func stageNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36)
}
