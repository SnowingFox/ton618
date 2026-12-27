package target

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// GitStatusAndDiffViaExec inspects git branch, porcelain status, numstat, and per-file unified diffs. It takes no lock
// (gitNoPromptEnv), because an agent may work there.
func GitStatusAndDiffViaExec(ctx context.Context, execFn func(context.Context, ExecRequest) (*ExecResult, error), cwd string) (*protocol.GitStatusAndDiff, error) {
	rootRes, err := execFn(ctx, ExecRequest{
		Command: "git",
		Args:    []string{"rev-parse", "--show-toplevel"},
		Cwd:     cwd,
		Env:     gitNoPromptEnv,
		Timeout: 6 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("git rev-parse: %w", err)
	}
	if rootRes == nil || rootRes.ExitCode != 0 {
		return &protocol.GitStatusAndDiff{
			IsRepo: false,
			Files:  []protocol.GitFileChange{},
			Diffs:  []protocol.DiffFileSummary{},
		}, nil
	}

	statusRes, err := execFn(ctx, ExecRequest{
		Command: "git",
		Args:    []string{"status", "--porcelain=v1", "-z", "-b"},
		Cwd:     cwd,
		Env:     gitNoPromptEnv,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}

	result := ParseGitPorcelain(strings.TrimRight(rootRes.Stdout, "\r\n"), statusRes.Stdout)

	// Gather numstat (unstaged + staged) to enrich per-file additions/deletions.
	stats := map[string][2]int{}
	for _, args := range [][]string{{"-c", "diff.relative=false", "diff", "--numstat", "-z"}, {"-c", "diff.relative=false", "diff", "--cached", "--numstat", "-z"}} {
		if nsRes, err := execFn(ctx, ExecRequest{
			Command: "git",
			Args:    args,
			Cwd:     cwd,
			Env:     gitNoPromptEnv,
			Timeout: 8 * time.Second,
		}); err == nil && nsRes != nil && nsRes.ExitCode == 0 {
			for file, n := range parseNumstat(nsRes.Stdout) {
				cur := stats[file]
				stats[file] = [2]int{cur[0] + n[0], cur[1] + n[1]}
			}
		}
	}

	for i := range result.Files {
		if st, ok := stats[result.Files[i].Path]; ok {
			add, del := st[0], st[1]
			result.Files[i].Additions = &add
			result.Files[i].Deletions = &del
			result.TotalAdditions += add
			result.TotalDeletions += del
		}
	}

	// Capture bounded unified diff split into per-file DiffFileSummary items.
	diffRes, err := execFn(ctx, ExecRequest{
		Command: gitDiffCommand + " HEAD 2>/dev/null || " + gitDiffCommand,
		Cwd:     cwd,
		Env:     gitNoPromptEnv,
		Shell:   true,
		Timeout: 10 * time.Second,
	})
	if err == nil && diffRes != nil && strings.TrimSpace(diffRes.Stdout) != "" {
		const maxDiffBytes = 256 * 1024
		diffText := diffRes.Stdout
		if len(diffText) > maxDiffBytes {
			diffText = textcut.Start(diffText, maxDiffBytes) + "\n... [diff truncated at 256 KiB]\n"
		}
		result.Diffs = SplitUnifiedDiff(diffText)
		if result.TotalAdditions == 0 && result.TotalDeletions == 0 {
			for _, d := range result.Diffs {
				result.TotalAdditions += d.Additions
				result.TotalDeletions += d.Deletions
			}
		}
	}

	return result, nil
}

// gitDiffCommand writes names as they are, except those with a quote, a backslash or a control character (unquoteGitName).
// Settings of the computer that write names in another way, or run another program, don't count.
const gitDiffCommand = "git -c core.quotePath=false -c diff.relative=false diff --no-color --no-ext-diff --submodule=short --src-prefix=a/ --dst-prefix=b/"

// parseNumstat reads `git diff --numstat -z`: added and deleted lines per file, by its new name.
func parseNumstat(out string) map[string][2]int {
	stats := map[string][2]int{}
	fields := strings.Split(out, "\x00")
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) < 3 {
			continue
		}
		file := parts[2]
		if file == "" && i+2 < len(fields) { // renamed: the old name and the new one follow
			file = fields[i+2]
			i += 2
		}
		add, _ := strconv.Atoi(parts[0]) // "-" for a binary file
		del, _ := strconv.Atoi(parts[1])
		stats[file] = [2]int{add, del}
	}
	return stats
}

// ParseGitPorcelain parses `git status --porcelain=v1 -z -b` output into GitStatusAndDiff.
func ParseGitPorcelain(repoRoot, porcelain string) *protocol.GitStatusAndDiff {
	res := &protocol.GitStatusAndDiff{
		IsRepo: true,
		Root:   repoRoot,
		Files:  make([]protocol.GitFileChange, 0),
		Diffs:  make([]protocol.DiffFileSummary, 0),
	}

	entries := strings.Split(porcelain, "\x00")
	for i := 0; i < len(entries); i++ {
		line := entries[i]
		if strings.HasPrefix(line, "## ") {
			parseBranchHeader(line[3:], res)
			continue
		}
		if len(line) < 4 {
			continue
		}
		x := line[0]
		y := line[1]
		pathPart, oldPath := line[3:], ""
		if (x == 'R' || x == 'C' || y == 'R' || y == 'C') && i+1 < len(entries) { // the old name follows
			i++
			oldPath = entries[i]
		}

		status := protocol.GitFileModified
		switch {
		case x == '?' && y == '?':
			status = protocol.GitFileUntracked
		case x == 'U' || y == 'U' || (x == 'A' && y == 'A') || (x == 'D' && y == 'D'):
			status = protocol.GitFileConflicted
		case x == 'R' || y == 'R':
			status = protocol.GitFileRenamed
		case x == 'D' || y == 'D':
			status = protocol.GitFileDeleted
		case x == 'A':
			status = protocol.GitFileAdded
		}
		staged := x != ' ' && x != '?'
		res.Dirty = true
		res.Files = append(res.Files, protocol.GitFileChange{
			Path:    pathPart,
			OldPath: oldPath,
			Status:  status,
			Staged:  staged,
		})
	}
	return res
}

// SplitUnifiedDiff splits a multi-file `git diff` string into per-file DiffFileSummary slices.
func SplitUnifiedDiff(unified string) []protocol.DiffFileSummary {
	if strings.TrimSpace(unified) == "" {
		return []protocol.DiffFileSummary{}
	}
	rawLines := strings.Split(strings.ReplaceAll(unified, "\r\n", "\n"), "\n")
	var chunks [][]string
	var cur []string
	for _, line := range rawLines {
		if strings.HasPrefix(line, "diff --") { // the lines of a file all begin with another character
			if len(cur) > 0 {
				chunks = append(chunks, cur)
			}
			cur = []string{line}
			continue
		}
		if len(cur) > 0 {
			cur = append(cur, line)
		}
	}
	if len(cur) > 0 {
		chunks = append(chunks, cur)
	}

	out := make([]protocol.DiffFileSummary, 0, len(chunks))
	for _, lines := range chunks {
		d := protocol.DiffFileSummary{
			Status: protocol.DiffFileModified,
			Patch:  strings.Join(lines, "\n"),
		}
		if len(lines) > 0 && strings.HasPrefix(lines[0], "diff --git ") {
			d.OldPath, d.Path = diffHeaderNames(strings.TrimPrefix(lines[0], "diff --git "))
			if d.OldPath == d.Path {
				d.OldPath = ""
			}
		}
		for _, line := range lines[1:] {
			switch {
			case strings.HasPrefix(line, "new file mode"):
				d.Status = protocol.DiffFileAdded
			case strings.HasPrefix(line, "deleted file mode"):
				d.Status = protocol.DiffFileDeleted
			case strings.HasPrefix(line, "rename from "):
				d.Status = protocol.DiffFileRenamed
				d.OldPath = unquoteGitName(strings.TrimPrefix(line, "rename from "))
			case strings.HasPrefix(line, "rename to "):
				d.Status = protocol.DiffFileRenamed
				d.Path = unquoteGitName(strings.TrimPrefix(line, "rename to "))
			case strings.HasPrefix(line, "copy from "):
				d.OldPath = unquoteGitName(strings.TrimPrefix(line, "copy from "))
			case strings.HasPrefix(line, "copy to "):
				d.Path = unquoteGitName(strings.TrimPrefix(line, "copy to "))
			case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
				d.Additions++
			case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
				d.Deletions++
			}
		}
		if d.Path != "" {
			out = append(out, d)
		}
	}
	return out
}

func parseBranchHeader(header string, res *protocol.GitStatusAndDiff) {
	header = strings.TrimSpace(header)
	if strings.HasPrefix(header, "No commits yet on ") {
		res.Branch = strings.TrimSpace(strings.TrimPrefix(header, "No commits yet on "))
		return
	}
	if strings.HasPrefix(header, "HEAD (no branch)") {
		res.Branch = "HEAD"
		return
	}

	branchPart := header
	if idx := strings.Index(header, " ["); idx >= 0 {
		bracket := strings.TrimSuffix(header[idx+2:], "]")
		branchPart = header[:idx]
		for _, tok := range strings.Split(bracket, ",") {
			tok = strings.TrimSpace(tok)
			if strings.HasPrefix(tok, "ahead ") {
				res.Ahead, _ = strconv.Atoi(strings.TrimPrefix(tok, "ahead "))
			} else if strings.HasPrefix(tok, "behind ") {
				res.Behind, _ = strconv.Atoi(strings.TrimPrefix(tok, "behind "))
			}
		}
	}
	if parts := strings.SplitN(branchPart, "...", 2); len(parts) == 2 {
		res.Branch = strings.TrimSpace(parts[0])
		res.Upstream = strings.TrimSpace(parts[1])
	} else {
		res.Branch = strings.TrimSpace(branchPart)
	}
}

// diffHeaderNames splits "a/<old> b/<new>". Without quotes a name can have spaces in it, and both are the same then, or
// lines with "rename from" and "rename to" follow.
func diffHeaderNames(header string) (oldName, newName string) {
	if half := len(header) / 2; len(header)%2 == 1 && header[half] == ' ' && strings.TrimPrefix(header[:half], "a/") == strings.TrimPrefix(header[half+1:], "b/") {
		name := strings.TrimPrefix(header[:half], "a/")
		return name, name
	}
	if q, err := strconv.QuotedPrefix(header); err == nil && len(q) < len(header) {
		oldName, newName = q, header[len(q)+1:]
	} else if i := strings.LastIndex(header, ` "b/`); i > 0 {
		oldName, newName = header[:i], header[i+1:]
	} else if i := strings.Index(header, " b/"); i > 0 {
		oldName, newName = header[:i], header[i+1:]
	} else {
		return "", ""
	}
	return strings.TrimPrefix(unquoteGitName(oldName), "a/"), strings.TrimPrefix(unquoteGitName(newName), "b/")
}

// unquoteGitName reads a name as git writes it in a diff: in quotes when a quote, a backslash or a control character is in it.
// It returns "" when it can't be read, so nobody takes it for another name.
func unquoteGitName(name string) string {
	if !strings.HasPrefix(name, `"`) {
		return name
	}
	plain, _ := strconv.Unquote(name)
	return plain
}
