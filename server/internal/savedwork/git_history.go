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

// EveryObject are the arguments of rev-list and pack-objects for all that a save has of a repository: every name, every
// worktree's HEAD and index, and what only a log still names, so older stashes too.
var EveryObject = []string{"--all", "--reflog", "--indexed-objects"}

// history is what the objects of a repository say.
type history struct {
	secrets   secrets
	trees     []string        // every folder of every version
	roots     map[string]bool // those that are the whole of a version
	missing   []string        // objects that aren't there. Only the contents of secret files may be missing, after a save
	tagged    []string        // what the tags with a text are on
	elsewhere bool            // a version of a file is only a pointer, and its content is somewhere else
}

// pointers begin the files that Git LFS puts in the place of the real ones. They are always small.
var pointers = [][]byte{[]byte("version https://git-lfs.github.com/spec/"), []byte("version https://hawser.github.com/spec/"), []byte("version http://git-media.io/v/")}

const maxPointer = 1024

// everyObject lists the objects that a save would have, one in a line, with one of its names or without, and those that are
// missing. A repository that came out of a save has no secret files.
func everyObject(ctx context.Context, dir string, names string) (there []string, missing []string, err error) {
	out, _, err := git(ctx, dir, append([]string{"rev-list", "--objects", names, "--missing=print"}, EveryObject...)...)
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if gone, ok := strings.CutPrefix(line, "?"); ok {
			missing = append(missing, gone)
		} else if line != "" {
			there = append(there, line)
		}
	}
	return there, missing, err
}

// readHistory looks at every object that a save would have, and at what is staged in these worktrees. For the names it reads
// the folders themselves: rev-list says only one name for each object, so a harmless name can hide a secret one.
func readHistory(ctx context.Context, dir string, worktrees []Worktree) (history, error) {
	h := history{secrets: newSecrets()}
	objects, missing, err := everyObject(ctx, dir, "--no-object-names")
	if err != nil {
		return h, err
	}
	h.missing = missing
	kinds, err := gitBatch(ctx, dir, strings.Join(objects, "\n"), "--batch-check=%(objecttype) %(objectname) %(objectsize)")
	if err != nil {
		return h, err
	}
	var tags, pointer strings.Builder // pointer: the files that can be one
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
		case f[0] == "tree":
			h.trees = append(h.trees, f[1])
		case f[0] == "tag":
			tags.WriteString(f[1] + "\n")
		case f[0] == "blob" && size <= maxPointer:
			pointer.WriteString(f[1] + "\n")
		case f[0] != "blob" && f[0] != "commit":
			return h, errUnclear
		}
	}
	err = eachObject(ctx, dir, pointer.String(), func(_ string, _ int, body []byte) error {
		h.elsewhere = h.elsewhere || slices.ContainsFunc(pointers, func(p []byte) bool { return bytes.HasPrefix(body, p) })
		return nil
	})
	if err != nil {
		return h, err
	}
	err = eachObject(ctx, dir, tags.String(), func(_ string, _ int, body []byte) error {
		line, _, _ := strings.Cut(string(body), "\n")
		object, ok := strings.CutPrefix(line, "object ")
		if h.tagged = append(h.tagged, object); !ok {
			return errUnclear
		}
		return nil
	})
	if err != nil {
		return h, err
	}
	roots, _, err := git(ctx, dir, "log", "--all", "--reflog", "--format=%T")
	if err != nil {
		return h, err
	}
	h.roots = map[string]bool{}
	for _, tree := range strings.Fields(roots) {
		h.roots[tree] = true
	}
	return h, h.secrets.find(ctx, dir, h.trees, worktrees)
}

// readDamaged finds secret files in a repository that Git can't read, or whose history is in another place. A save has its
// files all the same, so it helps to know what is secret in them. It takes what it can get.
func readDamaged(ctx context.Context, dir string) (h history) {
	h.secrets = newSecrets()
	out, _ := gitCommand(ctx, dir, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype) %(objectname)").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if tree, ok := strings.CutPrefix(line, "tree "); ok {
			h.trees = append(h.trees, tree)
		}
	}
	_ = h.secrets.find(ctx, dir, h.trees, nil)
	return h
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
func eachObject(ctx context.Context, dir, objects string, do func(object string, hash int, body []byte) error) error {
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
			if err := do(f[0], len(f[0])/2, body[:size]); err != nil {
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
