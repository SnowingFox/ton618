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
	"time"
)

// IsHostLocal reports whether t executes directly on this server process's local OS filesystem.
// Remote daemon nodes (Cloud sandboxes, Workstreams, paired remote devices) report Kind() == "local"
// because their daemon runs locally on the remote host; callers that materialize files MUST use
// IsHostLocal rather than comparing t.Kind() == "local" (TON-265).
func IsHostLocal(t ExecutionTarget) bool {
	_, ok := t.(*LocalTarget)
	return ok
}

// WriteFileStream materializes the contents of r at dir/fileName on tgt with 0700 directory
// permissions and 0600 file permissions, avoiding server /tmp writes when tgt is remote.
// For remote targets, stdout and stderr are drained concurrently while streaming stdin so
// ExecStream pipes can never deadlock.
func WriteFileStream(ctx context.Context, tgt ExecutionTarget, dir, fileName string, r io.Reader) (string, error) {
	if tgt == nil {
		return "", errors.New("execution target is required")
	}
	cleanDir, err := cleanStageDir(dir)
	if err != nil {
		return "", err
	}
	cleanName, err := cleanStageFileName(fileName)
	if err != nil {
		return "", err
	}

	if IsHostLocal(tgt) {
		if err := os.MkdirAll(cleanDir, 0o700); err != nil {
			return "", fmt.Errorf("create local staging dir: %w", err)
		}
		if err := os.Chmod(cleanDir, 0o700); err != nil {
			return "", fmt.Errorf("chmod local staging dir: %w", err)
		}
		dstPath := filepath.Join(cleanDir, cleanName)
		tmp, err := os.CreateTemp(cleanDir, ".ton618-stage-*")
		if err != nil {
			return "", fmt.Errorf("create local staging temp file: %w", err)
		}
		_, copyErr := io.Copy(tmp, r)
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil {
			_ = os.Remove(tmp.Name())
			if copyErr != nil {
				return "", copyErr
			}
			return "", closeErr
		}
		if err := os.Rename(tmp.Name(), dstPath); err != nil {
			_ = os.Remove(tmp.Name())
			return "", err
		}
		return dstPath, nil
	}

	remotePath := path.Join(cleanDir, cleanName)
	qDir := ShellQuote(cleanDir)
	qDst := ShellQuote(remotePath)
	qTmpPrefix := ShellQuote(path.Join(cleanDir, ".ton618-stage-"))
	cmd := strings.Join([]string{
		"set -e",
		"umask 077",
		"mkdir -p -m 700 " + qDir,
		"if [ -L " + qDir + " ]; then printf 'symlink\\n' >&2; exit 42; fi",
		"chmod 700 " + qDir,
		"tmp=" + qTmpPrefix + "$$." + stageNonce(),
		"trap 'rm -f \"$tmp\"' EXIT INT TERM",
		"if [ -L \"$tmp\" ] || [ -e \"$tmp\" ]; then printf 'symlink\\n' >&2; exit 42; fi",
		"cat > \"$tmp\"",
		"if [ -L " + qDst + " ]; then printf 'symlink\\n' >&2; exit 42; fi",
		"mv -f \"$tmp\" " + qDst,
		"trap - EXIT INT TERM",
	}, "\n")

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

	stderrMsg := strings.TrimSpace(errBuf.String())
	if waitErr != nil {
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

// RemoveDir removes a staged temporary directory on tgt (and optionally prunes parentDir if empty).
func RemoveDir(ctx context.Context, tgt ExecutionTarget, dir, pruneParent string) error {
	if tgt == nil {
		return nil
	}
	cleanDir, err := cleanStageDir(dir)
	if err != nil {
		return err
	}
	cleanParent := ""
	if strings.TrimSpace(pruneParent) != "" {
		if p, perr := cleanStageDir(pruneParent); perr == nil {
			cleanParent = p
		}
	}
	if IsHostLocal(tgt) {
		err := os.RemoveAll(cleanDir)
		if cleanParent != "" {
			_ = os.Remove(cleanParent)
		}
		return err
	}
	cmd := "rm -rf -- " + ShellQuote(cleanDir)
	if cleanParent != "" {
		cmd += " && rmdir -- " + ShellQuote(cleanParent) + " 2>/dev/null || true"
	}
	res, err := tgt.ExecOnce(ctx, ExecRequest{
		Command: cmd,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	if err != nil {
		return err
	}
	if res != nil && res.ExitCode != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exit status %d", res.ExitCode)
		}
		return fmt.Errorf("remove staged dir %s: %s", cleanDir, msg)
	}
	return nil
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
