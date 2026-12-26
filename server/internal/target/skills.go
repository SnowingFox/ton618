package target

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	skillRecordMarker = "===TON618_SKILL==="
	maxSkillReadBytes = 8192
	maxSkillDescRunes = 240
)

type skillRoot struct {
	relToHome bool   // true -> under $HOME; false -> under cwd
	subPath   string // e.g. ".claude/skills"
	scope     string // "project" | "user" | "system"
	source    string // "claude" | "codex" | "opencode" | "agents"
	mode      string // "skill_dir" (*/SKILL.md) | "command_md" (*.md)
}

func skillRootsForHarness(harness protocol.HarnessID, hasCwd bool) []skillRoot {
	var roots []skillRoot

	if hasCwd {
		switch harness {
		case protocol.HarnessClaudeCode:
			roots = append(roots,
				skillRoot{relToHome: false, subPath: ".claude/skills", scope: "project", source: "claude", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".agents/skills", scope: "project", source: "agents", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".claude/commands", scope: "project", source: "claude", mode: "command_md"},
			)
		case protocol.HarnessCodex:
			roots = append(roots,
				skillRoot{relToHome: false, subPath: ".codex/skills", scope: "project", source: "codex", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".agents/skills", scope: "project", source: "agents", mode: "skill_dir"},
			)
		case protocol.HarnessOpenCode:
			roots = append(roots,
				skillRoot{relToHome: false, subPath: ".opencode/skills", scope: "project", source: "opencode", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".agents/skills", scope: "project", source: "agents", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".claude/skills", scope: "project", source: "claude", mode: "skill_dir"},
			)
		default:
			roots = append(roots,
				skillRoot{relToHome: false, subPath: ".claude/skills", scope: "project", source: "claude", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".codex/skills", scope: "project", source: "codex", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".opencode/skills", scope: "project", source: "opencode", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".agents/skills", scope: "project", source: "agents", mode: "skill_dir"},
				skillRoot{relToHome: false, subPath: ".claude/commands", scope: "project", source: "claude", mode: "command_md"},
			)
		}
	}

	switch harness {
	case protocol.HarnessClaudeCode:
		roots = append(roots,
			skillRoot{relToHome: true, subPath: ".claude/skills", scope: "user", source: "claude", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".agents/skills", scope: "user", source: "agents", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".claude/commands", scope: "user", source: "claude", mode: "command_md"},
		)
	case protocol.HarnessCodex:
		roots = append(roots,
			skillRoot{relToHome: true, subPath: ".codex/skills", scope: "user", source: "codex", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".agents/skills", scope: "user", source: "agents", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".codex/skills/.system", scope: "system", source: "codex", mode: "skill_dir"},
		)
	case protocol.HarnessOpenCode:
		roots = append(roots,
			skillRoot{relToHome: true, subPath: ".config/opencode/skills", scope: "user", source: "opencode", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".opencode/skills", scope: "user", source: "opencode", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".agents/skills", scope: "user", source: "agents", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".claude/skills", scope: "user", source: "claude", mode: "skill_dir"},
		)
	default:
		roots = append(roots,
			skillRoot{relToHome: true, subPath: ".claude/skills", scope: "user", source: "claude", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".codex/skills", scope: "user", source: "codex", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".config/opencode/skills", scope: "user", source: "opencode", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".opencode/skills", scope: "user", source: "opencode", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".agents/skills", scope: "user", source: "agents", mode: "skill_dir"},
			skillRoot{relToHome: true, subPath: ".claude/commands", scope: "user", source: "claude", mode: "command_md"},
			skillRoot{relToHome: true, subPath: ".codex/skills/.system", scope: "system", source: "codex", mode: "skill_dir"},
		)
	}

	return roots
}

// SkillMeta holds parsed metadata from a SKILL.md or command markdown file.
type SkillMeta struct {
	Name          string
	Description   string
	ArgumentHint  string
	UserInvocable bool
}

// ParseSkillFrontmatter extracts name, description, argument-hint, and user-invocable
// from a SKILL.md / command markdown document.
func ParseSkillFrontmatter(raw, fallbackName string) SkillMeta {
	meta := SkillMeta{
		Name:          cleanSkillName(fallbackName),
		UserInvocable: true,
	}

	text := strings.TrimPrefix(raw, "\xef\xbb\xbf")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")

	bodyStart := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		endIdx := -1
		for i := 1; i < len(lines); i++ {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed == "---" || trimmed == "..." {
				endIdx = i
				break
			}
		}
		if endIdx > 0 {
			parseFrontmatterLines(lines[1:endIdx], &meta)
			bodyStart = endIdx + 1
		}
	}

	if meta.Name == "" {
		meta.Name = cleanSkillName(fallbackName)
	}
	if meta.Description == "" && bodyStart < len(lines) {
		meta.Description = extractBodyExcerpt(lines[bodyStart:])
	}
	meta.Description = truncateRunes(collapseWhitespace(meta.Description), maxSkillDescRunes)
	meta.ArgumentHint = collapseWhitespace(meta.ArgumentHint)
	return meta
}

func parseFrontmatterLines(lines []string, meta *SkillMeta) {
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Skip nested indented lines unless consumed by a parent key below.
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])

		isBlockScalar := val == ">" || val == ">-" || val == ">+" || val == "|" || val == "|-" || val == "|+"
		if isBlockScalar || val == "" {
			var blockParts []string
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.TrimSpace(next) == "" {
					if isBlockScalar {
						i++
						continue
					}
					break
				}
				if next[0] != ' ' && next[0] != '\t' {
					break
				}
				blockParts = append(blockParts, strings.TrimSpace(next))
				i++
			}
			val = strings.Join(blockParts, " ")
		} else {
			// Also gather folded continuation lines when an unquoted scalar wraps onto indented lines.
			if !strings.HasPrefix(val, "\"") && !strings.HasPrefix(val, "'") {
				parts := []string{val}
				for i+1 < len(lines) {
					next := lines[i+1]
					if strings.TrimSpace(next) == "" || (next[0] != ' ' && next[0] != '\t') {
						break
					}
					parts = append(parts, strings.TrimSpace(next))
					i++
				}
				val = strings.Join(parts, " ")
			}
			val = unquoteYAMLScalar(val)
		}

		switch key {
		case "name":
			if cleaned := cleanSkillName(val); cleaned != "" {
				meta.Name = cleaned
			}
		case "description":
			meta.Description = val
		case "argument-hint", "argumenthint", "argument_hint":
			meta.ArgumentHint = val
		case "user-invocable", "userinvocable", "user_invocable":
			if strings.EqualFold(strings.TrimSpace(val), "false") {
				meta.UserInvocable = false
			}
		}
	}
}

func cleanSkillName(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "/")
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	return s
}

func unquoteYAMLScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if s[0] == '"' && s[len(s)-1] == '"' {
			inner := s[1 : len(s)-1]
			inner = strings.ReplaceAll(inner, `\"`, `"`)
			inner = strings.ReplaceAll(inner, `\\`, `\`)
			return inner
		}
		if s[0] == '\'' && s[len(s)-1] == '\'' {
			inner := s[1 : len(s)-1]
			inner = strings.ReplaceAll(inner, `''`, `'`)
			return inner
		}
	}
	return s
}

func extractBodyExcerpt(lines []string) string {
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "```") || strings.HasPrefix(line, "---") {
			continue
		}
		line = strings.TrimLeft(line, "-*+> ")
		line = strings.ReplaceAll(line, "**", "")
		line = strings.ReplaceAll(line, "`", "")
		if strings.TrimSpace(line) != "" {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

func collapseWhitespace(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// DiscoverSkills locates user-invocable skills on execTarget for the given cwd and harness.
// Local targets scan the filesystem directly; remote/container targets use a single ExecOnce call.
// A skill of the project has to lie in cwd after links are resolved, unless links may lead anywhere (the computer's owner).
func DiscoverSkills(ctx context.Context, execTarget ExecutionTarget, cwd string, harness protocol.HarnessID, linksAnywhere bool) ([]protocol.SkillEntry, error) {
	if execTarget == nil {
		return []protocol.SkillEntry{}, nil
	}
	if lt, ok := execTarget.(*LocalTarget); ok {
		home, _ := os.UserHomeDir()
		return discoverSkillsLocal(lt.resolveCwd(cwd), home, harness, linksAnywhere), nil
	}
	return DiscoverSkillsViaExec(ctx, execTarget.ExecOnce, cwd, harness, linksAnywhere)
}

// skillPlaces says which skill files are shown, by their real paths.
type skillPlaces struct {
	cwd, home     string // without links, "" = there is none
	linksAnywhere bool
}

func (s skillPlaces) shows(scope, file string) bool {
	if privatePlace(file, s.home) {
		return false
	}
	return scope != "project" || s.linksAnywhere || (s.cwd != "" && insideFolder(file, s.cwd))
}

func discoverSkillsLocal(cwd, home string, harness protocol.HarnessID, linksAnywhere bool) []protocol.SkillEntry {
	cwd = strings.TrimSpace(cwd)
	places := skillPlaces{linksAnywhere: linksAnywhere}
	places.cwd, _ = filepath.EvalSymlinks(cwd)
	places.home, _ = filepath.EvalSymlinks(home)
	roots := skillRootsForHarness(harness, cwd != "")

	seen := make(map[string]bool)
	out := make([]protocol.SkillEntry, 0, 32)

	for _, root := range roots {
		base := cwd
		if root.relToHome {
			if home == "" {
				continue
			}
			base = home
		}
		if base == "" {
			continue
		}
		dir := filepath.Join(base, filepath.FromSlash(root.subPath))
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}

		for _, entry := range entries {
			name := entry.Name()
			if name == "" || strings.HasPrefix(name, ".") {
				continue
			}

			var filePath string
			var fallbackName string
			if root.mode == "skill_dir" {
				candidate := filepath.Join(dir, name, "SKILL.md")
				st, err := os.Stat(candidate)
				if err != nil || st.IsDir() {
					continue
				}
				filePath = candidate
				fallbackName = name
			} else {
				if !strings.HasSuffix(strings.ToLower(name), ".md") {
					continue
				}
				candidate := filepath.Join(dir, name)
				st, err := os.Stat(candidate)
				if err != nil || st.IsDir() {
					continue
				}
				filePath = candidate
				fallbackName = strings.TrimSuffix(name, filepath.Ext(name))
			}

			realPath, err := filepath.EvalSymlinks(filePath)
			if err != nil || !places.shows(root.scope, realPath) {
				continue
			}
			raw, err := readBoundedFile(realPath, maxSkillReadBytes)
			if err != nil {
				continue
			}
			meta := ParseSkillFrontmatter(raw, fallbackName)
			if !meta.UserInvocable || meta.Name == "" {
				continue
			}
			key := strings.ToLower(meta.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, protocol.SkillEntry{
				Name:         meta.Name,
				Description:  meta.Description,
				Scope:        root.scope,
				Source:       root.source,
				Path:         filePath,
				ArgumentHint: meta.ArgumentHint,
			})
		}
	}

	sortSkills(out)
	return out
}

func readBoundedFile(path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	buf, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	return string(buf), nil
}

// scanSkillsShellFn prints a record for each skill file and its first lines. A tab ends a field and a line break the record,
// so a file with one in its path is left out. Each record takes one subshell: a person can have hundreds of them.
const scanSkillsShellFn = `tab=$(printf '\t')
skill_record() {
  [ -f "$4" ] || return 0
  (
    enter_real "$4"
    case "$r$4" in *"$tab"*|*"$nl"*) exit 0 ;; esac
    printf '` + skillRecordMarker + `%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$r" "$3" "$4"
    name=./${r##*/}
    open_here && exec head -n 45 <&3
  ) 2>/dev/null
  printf '\n'
}
scan_skill_dir() {
  [ -d "$1" ] || return 0
  for d in "$1"/*; do
    [ -d "$d" ] && skill_record "$2" "$3" "${d##*/}" "$d/SKILL.md"
  done
}
scan_cmd_dir() {
  [ -d "$1" ] || return 0
  for f in "$1"/*.md; do
    m=${f##*/}; skill_record "$2" "$3" "${m%.md}" "$f"
  done
}
`

// DiscoverSkillsViaExec discovers skills on any ExecutionTarget (SSH, Docker, remote daemon)
// using a single POSIX sh ExecOnce invocation with no external dependencies.
func DiscoverSkillsViaExec(
	ctx context.Context,
	execFn func(context.Context, ExecRequest) (*ExecResult, error),
	cwd string,
	harness protocol.HarnessID,
	linksAnywhere bool,
) ([]protocol.SkillEntry, error) {
	cwd = strings.TrimSpace(cwd)
	roots := skillRootsForHarness(harness, cwd != "")

	var script strings.Builder
	script.WriteString(realPathsScript([]string{ShellPathExpr(cwd)}) + OpenFileShellFn + scanSkillsShellFn)

	for _, root := range roots {
		var dirExpr string
		if root.relToHome {
			dirExpr = fmt.Sprintf(`"$HOME/%s"`, root.subPath)
		} else {
			dirExpr = ShellQuote(strings.TrimRight(cwd, "/") + "/" + root.subPath)
		}
		fn := "scan_skill_dir"
		if root.mode == "command_md" {
			fn = "scan_cmd_dir"
		}
		script.WriteString(fmt.Sprintf("%s %s %s %s\n", fn, dirExpr, ShellQuote(root.scope), ShellQuote(root.source)))
	}

	res, err := execFn(ctx, ExecRequest{
		Command: script.String(),
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	if err != nil {
		return nil, fmt.Errorf("discover skills: %w", err)
	}
	if res == nil || strings.TrimSpace(res.Stdout) == "" {
		return []protocol.SkillEntry{}, nil
	}

	places := skillPlaces{linksAnywhere: linksAnywhere}
	real, home, err := parseRealPaths(res.Stdout, 1)
	if err != nil {
		return []protocol.SkillEntry{}, nil
	}
	places.cwd, places.home = real[0], home
	return parseSkillScanOutput(res.Stdout, places), nil
}

func parseSkillScanOutput(stdout string, places skillPlaces) []protocol.SkillEntry {
	seen := make(map[string]bool)
	out := make([]protocol.SkillEntry, 0, 32)

	var (
		inRecord     bool
		scope        string
		source       string
		fallbackName string
		filePath     string
		body         strings.Builder
	)

	flush := func() {
		if !inRecord {
			return
		}
		meta := ParseSkillFrontmatter(body.String(), fallbackName)
		if meta.UserInvocable && meta.Name != "" {
			key := strings.ToLower(meta.Name)
			if !seen[key] {
				seen[key] = true
				out = append(out, protocol.SkillEntry{
					Name:         meta.Name,
					Description:  meta.Description,
					Scope:        scope,
					Source:       source,
					Path:         filePath,
					ArgumentHint: meta.ArgumentHint,
				})
			}
		}
		inRecord = false
		body.Reset()
	}

	lines := strings.Split(strings.ReplaceAll(stdout, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, skillRecordMarker) {
			flush()
			header := strings.TrimPrefix(line, skillRecordMarker)
			parts := strings.SplitN(header, "\t", 5)
			if len(parts) < 5 || !places.shows(strings.TrimSpace(parts[0]), parts[2]) {
				continue
			}
			scope = strings.TrimSpace(parts[0])
			source = strings.TrimSpace(parts[1])
			fallbackName = strings.TrimSpace(parts[3])
			filePath = strings.TrimSpace(parts[4])
			inRecord = true
			continue
		}
		if inRecord {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	flush()

	sortSkills(out)
	return out
}

func skillScopeRank(scope string) int {
	switch scope {
	case "project":
		return 0
	case "user":
		return 1
	case "system":
		return 2
	default:
		return 3
	}
}

func sortSkills(skills []protocol.SkillEntry) {
	sort.Slice(skills, func(i, j int) bool {
		ri, rj := skillScopeRank(skills[i].Scope), skillScopeRank(skills[j].Scope)
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(skills[i].Name) < strings.ToLower(skills[j].Name)
	})
}
