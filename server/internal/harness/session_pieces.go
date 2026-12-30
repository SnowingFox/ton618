package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// sessionPieceBytes is how much of a session file goes through one command. A computer that is connected to the server answers in
// one frame of at most 16 MiB, and base64 inside JSON takes a third more.
const sessionPieceBytes = 6 << 20

// readSessionPieces reads the file at path, a shell expression, which has size bytes.
func readSessionPieces(ctx context.Context, execTarget target.ExecutionTarget, path, size string) ([]byte, error) {
	total, err := strconv.Atoi(strings.TrimSpace(size))
	if err != nil || total <= 0 || total > MaxSessionFileBytes {
		return nil, errors.New("unexpected size")
	}
	data := make([]byte, 0, total)
	for len(data) < total {
		script := fmt.Sprintf(`tail -c +%d %s | head -c %d | base64 | tr -d '\n'`, len(data)+1, path, min(sessionPieceBytes, total-len(data)))
		res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: script, Shell: true, Timeout: time.Minute})
		if err != nil {
			return nil, err
		}
		if res == nil || res.ExitCode != 0 {
			return nil, errors.New("a piece can't be read")
		}
		piece, err := base64.StdEncoding.DecodeString(strings.TrimSpace(res.Stdout))
		if err != nil {
			return nil, err
		}
		if len(piece) == 0 {
			return nil, errors.New("the file is shorter than it was")
		}
		data = append(data, piece...)
	}
	return data, nil
}

// writeSessionPieces writes data to dest, a shell expression, unless a file is there. The file gets its name only when it is whole.
func writeSessionPieces(ctx context.Context, execTarget target.ExecutionTarget, dest string, data []byte) error {
	run := func(script string, stdin []byte) (string, error) {
		res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: `p=` + dest + `; t="$p.ton618-tmp"; ` + script, Shell: true, Stdin: stdin, Timeout: time.Minute})
		if err != nil {
			return "", err
		}
		if res == nil || res.ExitCode != 0 {
			return "", errors.New("write session file: a step failed")
		}
		return strings.TrimSpace(res.Stdout), nil
	}
	there, err := run(`if [ -e "$p" ]; then echo there; else mkdir -p "$(dirname "$p")" && : > "$t"; fi`, nil)
	if err != nil || there == "there" {
		return err
	}
	for rest := data; len(rest) > 0; {
		n := min(sessionPieceBytes, len(rest))
		line := append([]byte(base64.StdEncoding.EncodeToString(rest[:n])), '\n')
		if _, err := run(`base64 -d >> "$t"`, line); err != nil {
			return err
		}
		rest = rest[n:]
	}
	_, err = run(fmt.Sprintf(`[ "$(wc -c < "$t")" -eq %d ] && mv -f "$t" "$p"`, len(data)), nil)
	return err
}

// PackSession and UnpackSession turn a session file into one block of bytes and back, for a copy that is kept elsewhere.
func PackSession(f *SessionFile) []byte {
	return append([]byte(f.Rel+"\n"), f.Data...)
}

func UnpackSession(f *SessionFile, packed []byte) error {
	rel, data, ok := bytes.Cut(packed, []byte("\n"))
	if !ok || len(data) == 0 {
		return errors.New("not a copy of a session")
	}
	f.Rel, f.Data = string(rel), data
	return nil
}
