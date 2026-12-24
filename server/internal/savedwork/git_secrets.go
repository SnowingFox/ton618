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

// secretNames looks for names on the deny list in every folder of the whole history, and in what is staged in these
// worktrees. It doesn't use the names that rev-list prints: that says only one for each object, so a harmless name can
// hide a secret one.
func secretNames(ctx context.Context, dir string, worktrees []Worktree) ([]string, error) {
	objects, _, err := git(ctx, dir, append([]string{"rev-list", "--objects", "--no-object-names"}, EveryObject...)...)
	if err != nil {
		return nil, err
	}
	kinds, err := gitBatch(ctx, dir, objects, "--batch-check=%(objecttype) %(objectname)")
	if err != nil {
		return nil, err
	}
	var trees strings.Builder
	for _, line := range strings.Split(string(kinds), "\n") {
		if kind, name, _ := strings.Cut(line, " "); kind == "tree" {
			trees.WriteString(name + "\n")
		} else if line != "" && kind != "commit" && kind != "blob" && kind != "tag" {
			return nil, errUnclear // "<object> missing"
		}
	}
	found := map[string]bool{}
	cmd := gitCommand(ctx, dir, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(trees.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("run git: %w", err)
	}
	perr := treeNames(bufio.NewReaderSize(out, 1<<20), func(name string, folder bool) {
		if folder { // the deny list asks some questions only about the last name of a path
			if cloudsync.IsSecretPath(name + "/x") {
				found[name+"/"] = true
			}
		} else if cloudsync.IsSecretPath(name) {
			found[name] = true
		}
	})
	_, _ = io.Copy(io.Discard, out)
	if err := cmd.Wait(); ctx.Err() != nil {
		return nil, ctx.Err()
	} else if err != nil || perr != nil || stderr.Len() > 0 {
		return nil, errUnclear
	}
	for _, w := range worktrees {
		for _, e := range w.Index {
			if cloudsync.IsSecretPath(e.Path) {
				found[e.Path] = true
			}
		}
	}
	var names []string
	for name := range found {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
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

// treeNames reads what cat-file --batch prints for trees, and says every name in them.
func treeNames(in *bufio.Reader, say func(name string, folder bool)) error {
	for {
		head, err := in.ReadString('\n') // "<object> tree <size>"
		if err == io.EOF && head == "" {
			return nil
		}
		f := strings.Fields(head)
		if err != nil || len(f) != 3 || f[1] != "tree" {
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
		for body = body[:size]; len(body) > 0; { // "<mode> <name>\0<object, half as long as in hex>"
			entry, rest, ok := bytes.Cut(body, []byte{0})
			mode, name, named := strings.Cut(string(entry), " ")
			if !ok || !named || len(rest) < len(f[0])/2 {
				return errUnclear
			}
			say(name, mode == "40000")
			body = rest[len(f[0])/2:]
		}
	}
}
