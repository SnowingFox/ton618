package savedwork

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// pointers begin the files that Git LFS puts in the place of the real ones. They are always small.
var pointers = [][]byte{[]byte("version https://git-lfs.github.com/spec/"), []byte("version https://hawser.github.com/spec/"), []byte("version http://git-media.io/v/")}

const maxPointer = 1024

func isPointer(body []byte) bool {
	return slices.ContainsFunc(pointers, func(p []byte) bool { return bytes.HasPrefix(body, p) })
}

// gitBatch runs cat-file over a list of objects.
func gitBatch(ctx context.Context, dir, objects, format string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := gitCommand(ctx, dir, "cat-file", format)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(objects), &stdout, &stderr
	if err := cmd.Run(); ctx.Err() != nil {
		return nil, ctx.Err()
	} else if err != nil || stderr.Len() > 0 {
		return nil, errUnclear
	}
	return stdout.Bytes(), nil
}

// eachObject reads the listed objects one after the other. One that is missing is errUnclear. hash is the length of an object's name in bytes.
func eachObject(ctx context.Context, dir, objects string, do func(object, kind string, hash int, body []byte) error) error {
	cmd := gitCommand(ctx, dir, "cat-file", "--batch")
	var stderr bytes.Buffer
	cmd.Stdin, cmd.Stderr = strings.NewReader(objects), &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("run git: %w", err)
	}
	rerr := func() error {
		in := bufio.NewReaderSize(out, 1<<20)
		for {
			head, err := in.ReadString('\n') // "<object> <kind> <size>"
			if err == io.EOF && head == "" {
				return nil
			}
			f := strings.Fields(head)
			if err != nil || len(f) != 3 {
				return errUnclear
			}
			size, err := strconv.Atoi(f[2])
			if err != nil {
				return errUnclear
			}
			body := make([]byte, size+1) // and a line end
			if _, err := io.ReadFull(in, body); err != nil {
				return errUnclear
			}
			if err := do(f[0], f[1], len(f[0])/2, body[:size]); err != nil {
				return err
			}
		}
	}()
	_, _ = io.Copy(io.Discard, out)
	if err := cmd.Wait(); ctx.Err() != nil {
		return ctx.Err()
	} else if err != nil || stderr.Len() > 0 {
		return errUnclear
	}
	return rerr
}
