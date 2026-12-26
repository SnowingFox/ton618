package target

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestParseSkillFrontmatter(t *testing.T) {
	t.Run("folded multiline description and argument hint", func(t *testing.T) {
		raw := `---
name: article-explainer-video
description: >-
  Turn technical articles into dual-pane
  editorial explainer videos.
argument-hint: "[url]"
---

# Article Explainer
`
		meta := ParseSkillFrontmatter(raw, "fallback")
		if meta.Name != "article-explainer-video" {
			t.Fatalf("Name = %q, want article-explainer-video", meta.Name)
		}
		if meta.Description != "Turn technical articles into dual-pane editorial explainer videos." {
			t.Fatalf("Description = %q", meta.Description)
		}
		if meta.ArgumentHint != "[url]" {
			t.Fatalf("ArgumentHint = %q, want [url]", meta.ArgumentHint)
		}
		if !meta.UserInvocable {
			t.Fatalf("expected UserInvocable=true")
		}
	})

	t.Run("respects user-invocable false", func(t *testing.T) {
		raw := "---\nname: internal-only\ndescription: Hidden\nuser-invocable: false\n---\n"
		meta := ParseSkillFrontmatter(raw, "internal-only")
		if meta.UserInvocable {
			t.Fatalf("expected UserInvocable=false")
		}
	})

	t.Run("falls back to body excerpt when no frontmatter", func(t *testing.T) {
		raw := "# Review Command\n\nInspect staged git changes for correctness bugs.\n"
		meta := ParseSkillFrontmatter(raw, "review")
		if meta.Name != "review" {
			t.Fatalf("Name = %q, want review", meta.Name)
		}
		if meta.Description != "Inspect staged git changes for correctness bugs." {
			t.Fatalf("Description = %q", meta.Description)
		}
	})
}

func TestDiscoverSkillsLocalAndViaExec(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	proj := filepath.Join(tmp, "project")

	writeFile := func(p, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	// Project skill overrides user skill of the same name.
	writeFile(filepath.Join(proj, ".claude/skills/paper/SKILL.md"), "---\nname: paper\ndescription: Project paper skill\n---\n")
	writeFile(filepath.Join(home, ".claude/skills/paper/SKILL.md"), "---\nname: paper\ndescription: User paper skill\n---\n")
	// User skill under .agents/skills symlinked into .claude/skills.
	writeFile(filepath.Join(home, ".agents/skills/tdd/SKILL.md"), "---\nname: tdd\ndescription: Test-driven development\n---\n")
	if err := os.Symlink(filepath.Join(home, ".agents/skills/tdd"), filepath.Join(home, ".claude/skills/tdd")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	// Hidden non-user-invocable skill.
	writeFile(filepath.Join(home, ".claude/skills/hidden/SKILL.md"), "---\nname: hidden\ndescription: Secret\nuser-invocable: false\n---\n")
	// Legacy Claude command markdown.
	writeFile(filepath.Join(proj, ".claude/commands/deploy.md"), "---\ndescription: Deploy staging\n---\n")
	// Codex system skill.
	writeFile(filepath.Join(home, ".codex/skills/.system/skill-creator/SKILL.md"), "---\nname: skill-creator\ndescription: Create skills\n---\n")

	claudeSkills := discoverSkillsLocal(proj, home, protocol.HarnessClaudeCode, false)
	if len(claudeSkills) != 3 {
		t.Fatalf("expected 3 claude skills, got %d: %+v", len(claudeSkills), claudeSkills)
	}
	// Project skills sorted alphabetically first: deploy, paper; then user: tdd.
	if claudeSkills[0].Name != "deploy" || claudeSkills[0].Scope != "project" {
		t.Fatalf("skill[0] = %+v, want project deploy", claudeSkills[0])
	}
	if claudeSkills[1].Name != "paper" || claudeSkills[1].Description != "Project paper skill" {
		t.Fatalf("skill[1] = %+v, want project paper override", claudeSkills[1])
	}
	if claudeSkills[2].Name != "tdd" || claudeSkills[2].Scope != "user" {
		t.Fatalf("skill[2] = %+v, want user tdd", claudeSkills[2])
	}

	// Verify DiscoverSkillsViaExec produces matching results via POSIX sh.
	lt := NewLocalTarget(proj, "", map[string]string{"HOME": home})
	viaExec, err := DiscoverSkillsViaExec(context.Background(), lt.ExecOnce, proj, protocol.HarnessClaudeCode, false)
	if err != nil {
		t.Fatalf("DiscoverSkillsViaExec: %v", err)
	}
	if len(viaExec) != len(claudeSkills) {
		t.Fatalf("viaExec count=%d, local count=%d (%+v)", len(viaExec), len(claudeSkills), viaExec)
	}
	for i := range claudeSkills {
		if viaExec[i].Name != claudeSkills[i].Name || viaExec[i].Description != claudeSkills[i].Description || viaExec[i].Scope != claudeSkills[i].Scope {
			t.Fatalf("mismatch at %d: exec=%+v local=%+v", i, viaExec[i], claudeSkills[i])
		}
	}

	// Codex discovers .agents/skills + .codex/skills/.system.
	codexSkills := discoverSkillsLocal(proj, home, protocol.HarnessCodex, false)
	if len(codexSkills) != 2 {
		t.Fatalf("expected 2 codex skills, got %d: %+v", len(codexSkills), codexSkills)
	}
	if codexSkills[0].Name != "tdd" || codexSkills[1].Name != "skill-creator" || codexSkills[1].Scope != "system" {
		t.Fatalf("unexpected codex skills: %+v", codexSkills)
	}
}
