package turn

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

var validSkillSlugRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

const (
	syncedSkillsManifest         = "$HOME/.ton618/synced-skills"
	syncedPersonalSkillsManifest = "$HOME/.ton618/synced-personal-skills"
	skillSyncMaxAttempts         = 2
	skillSyncAttemptTimeout      = 10 * time.Second
	skillSyncRetryBackoff        = 50 * time.Millisecond
)

type syncedSkillEntry struct {
	slug     string
	skill    protocol.WorkspaceSkill
	personal bool
}

// personalSkillsUserForThread returns the user ID whose personal skills may be synced into a
// sandbox/machine for thread, or "" when only workspace-scoped skills are allowed (TON-289).
//
// Personal skills are restricted strictly to private single-owner threads:
//   - Visibility must be "private" ("" or "workspace" is workspace-shared)
//   - Never a workstream (protocol.IsWorkstream) or crew of a workstream
//   - Never an integration thread (external chat participants may run turns in it)
//   - Never a thread with any other editors
//   - If a side thread, its parent must also satisfy these rules with the same creator
//   - If actingUserID is known, it must match the creator
func (c *Coordinator) personalSkillsUserForThread(ctx context.Context, thread protocol.Thread, actingUserID string) string {
	return c.personalSkillsUser(ctx, thread, actingUserID, true)
}

func (c *Coordinator) personalSkillsUser(ctx context.Context, thread protocol.Thread, actingUserID string, checkParent bool) string {
	if strings.TrimSpace(thread.Visibility) != "private" {
		return ""
	}
	if protocol.IsWorkstream(thread) || strings.TrimSpace(thread.IntegrationBotID) != "" {
		return ""
	}
	creator := strings.TrimSpace(thread.CreatedByUserID)
	if creator == "" {
		return ""
	}
	for _, id := range thread.EditorUserIDs {
		if id = strings.TrimSpace(id); id != "" && id != creator {
			return ""
		}
	}
	if acting := strings.TrimSpace(actingUserID); acting != "" && acting != creator {
		return ""
	}
	if parentID := strings.TrimSpace(thread.ParentThreadID); parentID != "" {
		if !checkParent || c.store == nil || parentID == thread.ID {
			return ""
		}
		parent, err := c.store.GetThread(ctx, parentID)
		if err != nil || parent.WorkspaceID != thread.WorkspaceID || strings.TrimSpace(parent.ParentThreadID) != "" {
			return ""
		}
		if c.personalSkillsUser(ctx, parent, actingUserID, false) != creator {
			return ""
		}
	}
	if capID := strings.TrimSpace(thread.CaptainID); capID != "" && c.store != nil {
		if cap, err := c.store.GetThread(ctx, capID); err == nil && protocol.IsWorkstream(cap) {
			return ""
		}
	}
	return creator
}

// syncSkillsToMachine materializes enabled workspace skills — and, strictly on private
// single-owner threads, the creator's personal skills — into ~/.claude/skills/<name>/SKILL.md,
// ~/.codex/skills/<name>/SKILL.md, and ~/.agents/skills/<name>/SKILL.md inside a cloud machine so
// Claude Code, Codex, and OpenCode discover them automatically. Previously synced skills that are
// no longer allowed (for example after a private thread is shared) are removed and verified absent
// from disk; callers must fail closed if reconciliation returns an error (TON-289, YM-250-1).
func (c *Coordinator) syncSkillsToMachine(ctx context.Context, execTarget target.ExecutionTarget, thread protocol.Thread, actingUserID string) error {
	c.cfgMu.RLock()
	st := c.skillsStore
	c.cfgMu.RUnlock()
	if st == nil {
		return nil
	}
	if execTarget == nil {
		return fmt.Errorf("sync skills: missing execution target")
	}
	personalUserID := c.personalSkillsUserForThread(ctx, thread, actingUserID)
	skills, err := st.ListWorkspaceSkillsForUser(ctx, thread.WorkspaceID, personalUserID)
	if err != nil {
		if personalUserID == "" {
			if wipeErr := c.wipeSyncedPersonalSkills(ctx, execTarget); wipeErr != nil {
				return fmt.Errorf("reconcile personal skills after store error (%v): %w", err, wipeErr)
			}
		}
		return nil
	}
	desired := filterDesiredSkills(skills, personalUserID)
	script := buildSkillSyncScript(desired)
	return c.execSkillScript(ctx, execTarget, script)
}

func (c *Coordinator) wipeSyncedPersonalSkills(ctx context.Context, execTarget target.ExecutionTarget) error {
	script := "set -e\n" +
		"if [ -f \"" + syncedPersonalSkillsManifest + "\" ]; then\n" +
		"  while IFS= read -r _old || [ -n \"$_old\" ]; do\n" +
		"    case \"$_old\" in \"\"|*/*|.|..) continue ;; esac\n" +
		"    for _root in \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"; do\n" +
		"      rm -rf -- \"$_root/$_old\"\n" +
		"      [ ! -e \"$_root/$_old\" ]\n" +
		"    done\n" +
		"  done < \"" + syncedPersonalSkillsManifest + "\"\n" +
		"  rm -f -- \"" + syncedPersonalSkillsManifest + "\"\n" +
		"  [ ! -e \"" + syncedPersonalSkillsManifest + "\" ]\n" +
		"fi\n"
	return c.execSkillScript(ctx, execTarget, script)
}

func (c *Coordinator) execSkillScript(ctx context.Context, execTarget target.ExecutionTarget, script string) error {
	if execTarget == nil {
		return fmt.Errorf("sync skills: missing execution target")
	}
	var lastErr error
	for attempt := 1; attempt <= skillSyncMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("sync skills: %w", err)
		}
		syncCtx, cancel := context.WithTimeout(ctx, skillSyncAttemptTimeout)
		res, err := execTarget.ExecOnce(syncCtx, target.ExecRequest{
			Command: script,
			Shell:   true,
			Timeout: skillSyncAttemptTimeout,
		})
		cancel()
		if err == nil && res != nil && res.ExitCode == 0 {
			return nil
		}
		switch {
		case err != nil:
			lastErr = fmt.Errorf("sync skills: %w", err)
		case res == nil:
			lastErr = fmt.Errorf("sync skills: empty exec result")
		default:
			if detail := firstLine(res.Stderr); detail != "" {
				lastErr = fmt.Errorf("sync skills: exit %d: %s", res.ExitCode, detail)
			} else {
				lastErr = fmt.Errorf("sync skills: exit %d", res.ExitCode)
			}
		}
		if attempt < skillSyncMaxAttempts {
			timer := time.NewTimer(skillSyncRetryBackoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return fmt.Errorf("sync skills: %w", ctx.Err())
			case <-timer.C:
			}
		}
	}
	return lastErr
}

func filterDesiredSkills(skills []protocol.WorkspaceSkill, personalUserID string) []syncedSkillEntry {
	bySlug := make(map[string]int, len(skills))
	desired := make([]syncedSkillEntry, 0, len(skills))
	for _, sk := range skills {
		if !sk.Enabled || strings.TrimSpace(sk.Content) == "" {
			continue
		}
		scope := strings.TrimSpace(sk.Scope)
		isPersonal := scope == "personal"
		if isPersonal {
			if personalUserID == "" || strings.TrimSpace(sk.OwnerUserID) != personalUserID {
				continue
			}
		} else if scope != "" && scope != "workspace" {
			continue
		}
		slug := sanitizeSkillName(sk.Name)
		if slug == "" {
			continue
		}
		entry := syncedSkillEntry{slug: slug, skill: sk, personal: isPersonal}
		if idx, ok := bySlug[slug]; ok {
			desired[idx] = entry
		} else {
			bySlug[slug] = len(desired)
			desired = append(desired, entry)
		}
	}
	return desired
}

func buildSkillSyncScript(desired []syncedSkillEntry) string {
	var sb strings.Builder
	sb.WriteString("set -e\n")
	if len(desired) == 0 {
		sb.WriteString("if [ -f \"" + syncedSkillsManifest + "\" ] || [ -f \"" + syncedPersonalSkillsManifest + "\" ]; then\n")
		sb.WriteString("  for _mf in \"" + syncedSkillsManifest + "\" \"" + syncedPersonalSkillsManifest + "\"; do\n")
		sb.WriteString("    [ -f \"$_mf\" ] || continue\n")
		sb.WriteString("    while IFS= read -r _old || [ -n \"$_old\" ]; do\n")
		sb.WriteString("      case \"$_old\" in \"\"|*/*|.|..) continue ;; esac\n")
		sb.WriteString("      for _root in \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"; do\n")
		sb.WriteString("        rm -rf -- \"$_root/$_old\"\n")
		sb.WriteString("        [ ! -e \"$_root/$_old\" ]\n")
		sb.WriteString("      done\n")
		sb.WriteString("    done < \"$_mf\"\n")
		sb.WriteString("    rm -f -- \"$_mf\"\n")
		sb.WriteString("    [ ! -e \"$_mf\" ]\n")
		sb.WriteString("  done\n")
		sb.WriteString("fi\n")
		return sb.String()
	}

	allSlugs := make([]string, 0, len(desired))
	var personalSlugs []string
	for _, entry := range desired {
		allSlugs = append(allSlugs, entry.slug)
		if entry.personal {
			personalSlugs = append(personalSlugs, entry.slug)
		}
	}
	keepPattern := strings.Join(allSlugs, "|")

	// Remove any previously synced skill directories that are no longer in the desired set.
	sb.WriteString("for _mf in \"" + syncedSkillsManifest + "\" \"" + syncedPersonalSkillsManifest + "\"; do\n")
	sb.WriteString("  [ -f \"$_mf\" ] || continue\n")
	sb.WriteString("  while IFS= read -r _old || [ -n \"$_old\" ]; do\n")
	sb.WriteString("    case \"$_old\" in \"\"|*/*|.|..|" + keepPattern + ") continue ;; esac\n")
	sb.WriteString("    for _root in \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"; do\n")
	sb.WriteString("      rm -rf -- \"$_root/$_old\"\n")
	sb.WriteString("      [ ! -e \"$_root/$_old\" ]\n")
	sb.WriteString("    done\n")
	sb.WriteString("  done < \"$_mf\"\n")
	sb.WriteString("done\n")

	sb.WriteString("mkdir -p \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\" \"$HOME/.ton618\"\n")
	for _, entry := range desired {
		slug := entry.slug
		sk := entry.skill
		b64 := base64.StdEncoding.EncodeToString([]byte(sk.Content))
		sb.WriteString(fmt.Sprintf(
			"for _root in \"$HOME/.claude/skills\" \"$HOME/.codex/skills\" \"$HOME/.agents/skills\"; do\n"+
				"  rm -rf -- \"$_root/%s\"\n"+
				"  mkdir -p -- \"$_root/%s\"\n"+
				"  printf '%%s' '%s' | base64 -d > \"$_root/%s/SKILL.md\"\n"+
				"done\n",
			slug, slug, b64, slug,
		))
		if len(sk.Files) > 0 {
			keys := make([]string, 0, len(sk.Files))
			for rel := range sk.Files {
				keys = append(keys, rel)
			}
			sort.Strings(keys)
			for _, rel := range keys {
				body := sk.Files[rel]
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
		}
	}

	sb.WriteString(fmt.Sprintf("printf '%%s\\n' %s > \"%s.tmp\" && mv -f -- \"%s.tmp\" \"%s\"\n", strings.Join(allSlugs, " "), syncedSkillsManifest, syncedSkillsManifest, syncedSkillsManifest))
	if len(personalSlugs) > 0 {
		sb.WriteString(fmt.Sprintf("printf '%%s\\n' %s > \"%s.tmp\" && mv -f -- \"%s.tmp\" \"%s\"\n", strings.Join(personalSlugs, " "), syncedPersonalSkillsManifest, syncedPersonalSkillsManifest, syncedPersonalSkillsManifest))
	} else {
		sb.WriteString("rm -f -- \"" + syncedPersonalSkillsManifest + "\" && [ ! -e \"" + syncedPersonalSkillsManifest + "\" ]\n")
	}
	return sb.String()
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
