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

// writeSessionPieces is WriteSessionFile for data that is too much for one command. dest is a shell expression, and
// takeName gives the file that name once it is whole.
func writeSessionPieces(ctx context.Context, execTarget target.ExecutionTarget, dest string, data []byte, takeName string) error {
	run := func(script string, stdin []byte) error {
		res, err := execTarget.ExecOnce(ctx, target.ExecRequest{Command: `p=` + dest + `; t="$p.ton618-tmp"; ` + script, Shell: true, Stdin: stdin, Timeout: time.Minute})
		if err != nil {
			return err
		}
		switch {
		case res != nil && res.ExitCode == 0:
			return nil
		case res != nil && res.ExitCode == severalSessionFiles:
			return ErrOtherSessionFile
		}
		return errors.New("write session file: a step failed")
	}
	if err := run(`mkdir -p "$(dirname "$p")" && : > "$t"`, nil); err != nil {
		return err
	}
	for rest := data; len(rest) > 0; {
		n := min(sessionPieceBytes, len(rest))
		line := append([]byte(base64.StdEncoding.EncodeToString(rest[:n])), '\n')
		if err := run(`base64 -d >> "$t"`, line); err != nil {
			return err
		}
		rest = rest[n:]
	}
	return run(fmt.Sprintf(`[ "$(wc -c < "$t")" -eq %d ] || exit 1; `, len(data))+takeName, nil)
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
