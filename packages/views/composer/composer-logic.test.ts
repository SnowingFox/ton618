import { describe, expect, test } from "bun:test";
import type { SkillEntry } from "@ton618/core";
import {
  BTW_PREFIX,
  PLAN_PREFIX,
  SIDE_PREFIX,
  extractSkillMentions,
  filterSkills,
  filterSlashCommands,
  getActiveSlashToken,
  getSkillNamesFromAttachments,
  hasLeadingBtwToken,
  hasLeadingPlanToken,
  hasLeadingSideToken,
  prependLeadingPlanToken,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
  stripLeadingBtwToken,
  stripLeadingPlanToken,
  stripLeadingSideToken,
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
  test("includes /side and /btw in slash command menu", () => {
    const btwMatches = filterSlashCommands("btw");
    expect(btwMatches.map((m) => m.command)).toEqual(["/btw"]);
    expect(btwMatches[0]?.description).toContain("without interrupting");

    const sideMatches = filterSlashCommands("side");
    expect(sideMatches.map((m) => m.command)).toContain("/side");
    expect(sideMatches.find((m) => m.command === "/side")?.label).toBe("New side thread");
  });

  test("matches /plan, /side and /btw prefixes", () => {
    expect(PLAN_PREFIX.test("/plan refactor auth")).toBe(true);
    expect(PLAN_PREFIX.test("/plan")).toBe(false);
    expect(hasLeadingPlanToken("/plan")).toBe(true);
    expect(hasLeadingPlanToken("/planning")).toBe(false);
    expect(BTW_PREFIX.test("/btw what port is postgres on?")).toBe(true);
    expect(BTW_PREFIX.test("/btw")).toBe(false);
    expect(SIDE_PREFIX.test("/side what is this?")).toBe(true);
    expect(SIDE_PREFIX.test("/side")).toBe(false);
    expect(hasLeadingBtwToken("/btw")).toBe(true);
    expect(hasLeadingBtwToken("/side what is this?")).toBe(true);
    expect(hasLeadingSideToken("/side what is this?")).toBe(true);
    expect(hasLeadingSideToken("/btw what is this?")).toBe(false);
    expect(hasLeadingBtwToken("/btwfoo")).toBe(false);
    expect(hasLeadingBtwToken("/sidebar")).toBe(false);
    expect(stripLeadingBtwToken("/side 询问这是什么")).toBe("询问这是什么");
    expect(stripLeadingSideToken("/side 询问这是什么")).toBe("询问这是什么");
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

    const sideSegs = tokenizeComposerText("/side 询问这是什么", SAMPLE_SKILL_NAMES);
    expect(sideSegs.map((s) => ({ kind: s.kind, text: s.text }))).toEqual([
      { kind: "btw", text: "/side" },
      { kind: "text", text: " 询问这是什么" },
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
  test("routes `/btw <question>` and `/side <question>` directly to btw even while streaming", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/btw why did the build fail?",
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "btw", question: "why did the build fail?" });

    expect(
      resolveComposerSubmitAction({
        value: "/side 询问这是什么",
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "btw", question: "询问这是什么" });
  });

  test("does not submit bare `/btw`, bare `/side`, or bare `/plan` without prompt text", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/btw   ",
        isStreaming: false,
        hasAttachments: true,
      }),
    ).toEqual({ type: "none" });

    expect(
      resolveComposerSubmitAction({
        value: "/side   ",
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
