import { describe, expect, test } from "bun:test";
import type { SkillEntry } from "@ton618/core";
import {
  BTW_PREFIX,
  PLAN_PREFIX,
  extractSkillMentions,
  filterSkills,
  filterSlashCommands,
  getActiveSlashToken,
  getSkillNamesFromAttachments,
  hasLeadingBtwToken,
  hasLeadingPlanToken,
  prependLeadingPlanToken,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
  stripLeadingPlanToken,
  tokenizeComposerText,
} from "./composer-logic";

const SAMPLE_SKILLS: SkillEntry[] = [
  {
    name: "paper",
    description: "Summarize and analyze research papers",
    scope: "project",
    source: "claude",
    path: "/repo/.claude/skills/paper/SKILL.md",
  },
  {
    name: "code-review",
    description: "Review the current diff for correctness bugs",
    scope: "user",
    source: "claude",
    path: "/home/.claude/skills/code-review/SKILL.md",
  },
  {
    name: "tdd",
    description: "Test-driven development red-green-refactor workflow",
    scope: "user",
    source: "agents",
    path: "/home/.agents/skills/tdd/SKILL.md",
  },
  {
    name: "lark-doc",
    description: "Read and edit Feishu documents",
    scope: "user",
    source: "claude",
    path: "/home/.claude/skills/lark-doc/SKILL.md",
  },
];

const SAMPLE_SKILL_NAMES = new Set(SAMPLE_SKILLS.map((s) => s.name));

describe("composer slash commands, skills & inline tokenization", () => {
  test("includes /btw in slash command menu", () => {
    const matches = filterSlashCommands("btw");
    expect(matches.map((m) => m.command)).toEqual(["/btw"]);
    expect(matches[0]?.description).toContain("without interrupting");
  });

  test("matches /plan and /btw prefixes", () => {
    expect(PLAN_PREFIX.test("/plan refactor auth")).toBe(true);
    expect(PLAN_PREFIX.test("/plan")).toBe(false);
    expect(hasLeadingPlanToken("/plan")).toBe(true);
    expect(hasLeadingPlanToken("/planning")).toBe(false);
    expect(BTW_PREFIX.test("/btw what port is postgres on?")).toBe(true);
    expect(BTW_PREFIX.test("/btw")).toBe(false);
    expect(hasLeadingBtwToken("/btw")).toBe(true);
    expect(hasLeadingBtwToken("/btwfoo")).toBe(false);
    expect(prependLeadingPlanToken("fix auth")).toBe("/plan fix auth");
    expect(prependLeadingPlanToken("/plan fix auth")).toBe("/plan fix auth");
    expect(stripLeadingPlanToken("/plan fix auth")).toBe("fix auth");
  });

  test("getActiveSlashToken works at start and mid-sentence without matching paths or URLs", () => {
    expect(getActiveSlashToken("/code-review", 12)).toEqual({
      start: 0,
      query: "code-review",
      isAtStart: true,
    });
    expect(getActiveSlashToken("/plan /lark", 11)).toEqual({
      start: 6,
      query: "lark",
      isAtStart: false,
    });
    expect(getActiveSlashToken("帮我用 /lark-doc", 13)).toEqual({
      start: 4,
      query: "lark-doc",
      isAtStart: false,
    });
    expect(getActiveSlashToken("/Users/alice/file.ts", 20)).toBeNull();
    expect(getActiveSlashToken("https://example.com/paper", 25)).toBeNull();
    // Caret in the middle of a token does not pop up the menu
    expect(getActiveSlashToken("/lark-doc", 5)).toBeNull();
  });

  test("filterSkills ranks exact, prefix, segment-prefix, and description matches", () => {
    expect(filterSkills(SAMPLE_SKILLS, "review").map((s) => s.name)).toEqual([
      "code-review",
    ]);
    expect(filterSkills(SAMPLE_SKILLS, "doc").map((s) => s.name)).toEqual([
      "lark-doc",
    ]);
    expect(filterSkills(SAMPLE_SKILLS, "feishu").map((s) => s.name)).toEqual([
      "lark-doc",
    ]);
  });

  test("tokenizeComposerText highlights /plan, /btw, and known /<skill> byte-for-byte", () => {
    const text = "/plan 请用 /lark-doc 总结 /paper 文档，路径 /Users/paper/a.md";
    const segs = tokenizeComposerText(text, SAMPLE_SKILL_NAMES);
    expect(segs.map((s) => s.text).join("")).toBe(text);
    expect(
      segs
        .filter((s) => s.kind !== "text")
        .map((s) => ({ kind: s.kind, text: s.text })),
    ).toEqual([
      { kind: "plan", text: "/plan" },
      { kind: "skill", text: "/lark-doc" },
      { kind: "skill", text: "/paper" },
    ]);

    const btwSegs = tokenizeComposerText("/btw /paper what is this?", SAMPLE_SKILL_NAMES);
    expect(btwSegs.map((s) => ({ kind: s.kind, text: s.text }))).toEqual([
      { kind: "btw", text: "/btw" },
      { kind: "text", text: " /paper what is this?" },
    ]);
  });

  test("extractSkillMentions deduplicates matched skills and getSkillNamesFromAttachments reads skill kinds", () => {
    const matched = extractSkillMentions(
      "/lark-doc compare with /paper and /lark-doc again",
      SAMPLE_SKILLS,
    );
    expect(matched.map((s) => s.name)).toEqual(["lark-doc", "paper"]);

    const fromAtt = getSkillNamesFromAttachments([
      { id: "skill:lark-doc", kind: "skill", name: "lark-doc" },
      { id: "img-1", kind: "image", name: "shot.png" },
    ]);
    expect([...fromAtt]).toEqual(["lark-doc"]);
  });
});

describe("resolveComposerSubmitAction", () => {
  test("routes `/btw <question>` directly to btw even while streaming", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/btw why did the build fail?",
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "btw", question: "why did the build fail?" });
  });

  test("does not submit bare `/btw` or bare `/plan` without prompt text", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/btw   ",
        isStreaming: false,
        hasAttachments: true,
      }),
    ).toEqual({ type: "none" });

    expect(
      resolveComposerSubmitAction({
        value: "/plan  ",
        isStreaming: false,
        hasAttachments: false,
      }),
    ).toEqual({ type: "none" });
  });

  test("routes `/plan <prompt>` with planMode=true and strips leading `/plan `", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/plan /lark-doc design the sync flow",
        isStreaming: false,
        hasAttachments: false,
        availableSkills: SAMPLE_SKILLS,
      }),
    ).toEqual({
      type: "submit",
      text: "/lark-doc design the sync flow",
      planMode: true,
      skills: [SAMPLE_SKILLS[3]!],
    });
  });

  test("routes exact immediate commands like /compact and /clear to slash", () => {
    const res = resolveComposerSubmitAction({
      value: "/compact",
      isStreaming: false,
      hasAttachments: false,
    });
    expect(res.type).toBe("slash");
    if (res.type === "slash") {
      expect(res.command.id).toBe("compact");
    }
  });

  test("routes normal message and skill invocations to steer while streaming and submit when idle", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/lark-doc",
        isStreaming: false,
        hasAttachments: false,
        availableSkills: SAMPLE_SKILLS,
      }),
    ).toEqual({
      type: "submit",
      text: "/lark-doc",
      planMode: false,
      skills: [SAMPLE_SKILLS[3]!],
    });

    expect(
      resolveComposerSubmitAction({
        value: "check the logs with /tdd",
        isStreaming: true,
        hasAttachments: false,
        availableSkills: SAMPLE_SKILLS,
      }),
    ).toEqual({
      type: "steer",
      text: "check the logs with /tdd",
      planMode: false,
      skills: [SAMPLE_SKILLS[2]!],
    });
  });

  test("allows sending image-only message when idle", () => {
    expect(
      resolveComposerSubmitAction({
        value: "",
        isStreaming: false,
        hasAttachments: true,
      }),
    ).toEqual({ type: "submit", text: "", planMode: false, skills: [] });
  });
});

describe("resolveComposerPrimaryControl", () => {
  test("shows Stop only when streaming with no sendable input, and Send otherwise", () => {
    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "",
        hasAttachments: false,
      }),
    ).toBe("stop");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "/btw ",
        hasAttachments: true,
      }),
    ).toBe("stop");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "/btw what port?",
        hasAttachments: false,
      }),
    ).toBe("send");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "/lark-doc",
        hasAttachments: false,
      }),
    ).toBe("send");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: true,
        value: "   ",
        hasAttachments: true,
      }),
    ).toBe("send");

    expect(
      resolveComposerPrimaryControl({
        isStreaming: false,
        value: "",
        hasAttachments: false,
      }),
    ).toBe("send");
  });
});
