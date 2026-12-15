package turn

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

var validSkillSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// syncSkillsToMachine materializes enabled workspace & personal skills into
// ~/.claude/skills/<name>/SKILL.md, ~/.codex/skills/<name>/SKILL.md, and
// ~/.agents/skills/<name>/SKILL.md inside a cloud machine so Claude Code, Codex,
// and OpenCode discover them automatically.
func (c *Coordinator) syncSkillsToMachine(ctx context.Context, execTarget target.ExecutionTarget, thread protocol.Thread) {
	c.cfgMu.RLock()
	st := c.skillsStore
	c.cfgMu.RUnlock()
	if st == nil || execTarget == nil {
		return
	}
	skills, err := st.ListWorkspaceSkillsForUser(ctx, thread.WorkspaceID, thread.CreatedByUserID)
	if err != nil || len(skills) == 0 {
		return
	}
	// Build a single compact shell script that writes SKILL.md (and any extra files) using base64.
	var sb strings.Builder
	sb.WriteString("set -e\n")
	sb.WriteString("mkdir -p \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"\n")
	count := 0
	for _, sk := range skills {
		if !sk.Enabled || strings.TrimSpace(sk.Content) == "" {
			continue
		}
		slug := sanitizeSkillName(sk.Name)
		if slug == "" {
			continue
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(sk.Content))
		sb.WriteString(fmt.Sprintf(
			"for _root in \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"; do\n"+
				"  mkdir -p \"$_root/%s\"\n"+
				"  printf '%%s' '%s' | base64 -d > \"$_root/%s/SKILL.md\"\n"+
				"done\n",
			slug, b64, slug,
		))
		for rel, body := range sk.Files {
			clean := path.Clean("/" + strings.TrimSpace(rel))
			clean = strings.TrimPrefix(clean, "/")
			if clean == "" || clean == "." || strings.Contains(clean, "..") || strings.ContainsAny(clean, "'\"$`\\;\n\r") {
				continue
			}
			fb64 := base64.StdEncoding.EncodeToString([]byte(body))
			dir := path.Dir(clean)
			mkdirLine := ""
			if dir != "." && dir != "" {
				mkdirLine = "  mkdir -p -- \"$_root/\"" + target.ShellQuote(slug+"/"+dir) + "\n"
			}
			sb.WriteString(fmt.Sprintf(
				"for _root in \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"; do\n%s"+
					"  printf '%%s' '%s' | base64 -d > \"$_root/\"%s\n"+
					"done\n",
				mkdirLine, fb64, target.ShellQuote(slug+"/"+clean),
			))
		}
		count++
	}
	if count == 0 {
		return
	}
	syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = execTarget.ExecOnce(syncCtx, target.ExecRequest{
		Command: sb.String(),
		Shell:   true,
		Timeout: 10 * time.Second,
	})
}

func sanitizeSkillName(raw string) string {
	s := strings.TrimSpace(raw)
	if validSkillSlugRe.MatchString(s) {
		return s
	}
	var out strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			out.WriteRune(r)
		} else if r == ' ' || r == '/' {
			out.WriteByte('-')
		}
		if out.Len() >= 64 {
			break
		}
	}
	res := strings.Trim(out.String(), "-._")
	if !validSkillSlugRe.MatchString(res) {
		return ""
	}
	return res
}
