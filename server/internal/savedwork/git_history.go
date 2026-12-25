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

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
)

// EveryObject are the arguments of rev-list and pack-objects for all that a save has of a repository: every name, every
// worktree's HEAD and index, and what only a log still names, so older stashes too.
var EveryObject = []string{"--all", "--reflog", "--indexed-objects"}

// history is what the objects of a repository say.
type history struct {
	secret    []string // names on the deny list, in any folder of any version, or staged
	elsewhere bool     // a version of a file is only a pointer, and its content is somewhere else
}

// pointers begin the files that Git LFS puts in the place of the real ones. They are always small.
var pointers = [][]byte{[]byte("version https://git-lfs.github.com/spec/"), []byte("version https://hawser.github.com/spec/"), []byte("version http://git-media.io/v/")}

const maxPointer = 1024

// readHistory looks at every object that a save would have, and at what is staged in these worktrees. For the names it reads
// the folders themselves: rev-list says only one name for each object, so a harmless name can hide a secret one.
func readHistory(ctx context.Context, dir string, worktrees []Worktree) (history, error) {
	var h history
	objects, _, err := git(ctx, dir, append([]string{"rev-list", "--objects", "--no-object-names"}, EveryObject...)...)
	if err != nil {
		return h, err
	}
	kinds, err := gitBatch(ctx, dir, objects, "--batch-check=%(objecttype) %(objectname) %(objectsize)")
	if err != nil {
		return h, err
	}
	var read strings.Builder // the folders, and the files that can be pointers
	for _, line := range strings.Split(string(kinds), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, " ")
		if len(f) != 3 { // "<object> missing"
			return h, errUnclear
		}
		size, err := strconv.ParseInt(f[2], 10, 64)
		switch {
		case err != nil:
			return h, errUnclear
		case f[0] == "tree", f[0] == "blob" && size <= maxPointer:
			read.WriteString(f[1] + "\n")
		case f[0] != "blob" && f[0] != "commit" && f[0] != "tag":
			return h, errUnclear
		}
	}
	found := map[string]bool{}
	err = eachObject(ctx, dir, read.String(), func(kind string, hash int, body []byte) error {
		if kind == "blob" {
			h.elsewhere = h.elsewhere || slices.ContainsFunc(pointers, func(p []byte) bool { return bytes.HasPrefix(body, p) })
			return nil
		}
		return treeNames(body, hash, func(name string, folder bool) {
			if folder { // the deny list asks some questions only about the last name of a path
				if cloudsync.IsSecretPath(name + "/x") {
					found[name+"/"] = true
				}
			} else if cloudsync.IsSecretPath(name) {
				found[name] = true
			}
		})
	})
	for _, w := range worktrees {
		for _, e := range w.Index {
			if cloudsync.IsSecretPath(e.Path) {
				found[e.Path] = true
			}
		}
	}
	for name := range found {
		h.secret = append(h.secret, name)
	}
	slices.Sort(h.secret)
	return h, err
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
func eachObject(ctx context.Context, dir, objects string, do func(kind string, hash int, body []byte) error) error {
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
			if err := do(f[1], len(f[0])/2, body[:size]); err != nil {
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

// treeNames says every name in a folder of the history: "<mode> <name>\0<object>", one after the other.
func treeNames(body []byte, hash int, say func(name string, folder bool)) error {
	for len(body) > 0 {
		entry, rest, ok := bytes.Cut(body, []byte{0})
		mode, name, named := strings.Cut(string(entry), " ")
		if !ok || !named || len(rest) < hash {
			return errUnclear
		}
		say(name, mode == "40000")
		body = rest[hash:]
	}
	return nil
}
