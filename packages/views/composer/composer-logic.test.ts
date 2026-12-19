import { describe, expect, test } from "bun:test";
import type { SkillEntry } from "@galaxia/core";
import {
  PLAN_PREFIX,
  SIDE_PREFIX,
  extractSkillMentions,
  filterSkills,
  filterSlashCommands,
  getActiveSlashToken,
  getSkillNamesFromAttachments,
  hasLeadingPlanToken,
  hasLeadingSideToken,
  mentionTokensFromAttachments,
  prependLeadingPlanToken,
  pruneMentionAttachments,
  resolveComposerPrimaryControl,
  resolveComposerSubmitAction,
  shouldShowComposerRunningIndicator,
  splitMentionSegments,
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
  test("typing btw shows /side; there is no separate /btw command", () => {
    const btwMatches = filterSlashCommands("btw");
    expect(btwMatches.map((m) => m.command)).toEqual(["/side"]);
    expect(btwMatches[0]?.description).toContain("without interrupting");
    expect(filterSlashCommands("").map((m) => m.command)).not.toContain("/btw");

    const sideMatches = filterSlashCommands("side");
    expect(sideMatches.map((m) => m.command)).toContain("/side");
    expect(sideMatches.find((m) => m.command === "/side")?.label).toBe("New side thread");
  });

  test("matches /plan and /side prefixes, with /btw as an alias of /side", () => {
    expect(PLAN_PREFIX.test("/plan refactor auth")).toBe(true);
    expect(PLAN_PREFIX.test("/plan")).toBe(false);
    expect(hasLeadingPlanToken("/plan")).toBe(true);
    expect(hasLeadingPlanToken("/planning")).toBe(false);
    expect(SIDE_PREFIX.test("/side what is this?")).toBe(true);
    expect(SIDE_PREFIX.test("/btw what port is postgres on?")).toBe(true);
    expect(SIDE_PREFIX.test("/side")).toBe(false);
    expect(hasLeadingSideToken("/side what is this?")).toBe(true);
    expect(hasLeadingSideToken("/btw what is this?")).toBe(true);
    expect(hasLeadingSideToken("/btwfoo")).toBe(false);
    expect(hasLeadingSideToken("/sidebar")).toBe(false);
    expect(stripLeadingSideToken("/side 询问这是什么")).toBe("询问这是什么");
    expect(stripLeadingSideToken("/btw 询问这是什么")).toBe("询问这是什么");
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

  test("tokenizeComposerText highlights /plan, /side (and /btw), and known /<skill> byte-for-byte", () => {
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

  test("/outcomes new is a command token in the composer and a marked send (TON-176)", () => {
    const text = "/outcomes new 把 CI p90 降到 5 分钟 /paper";
    const segs = tokenizeComposerText(text, SAMPLE_SKILL_NAMES);
    expect(segs.map((s) => s.text).join("")).toBe(text);
    // The goal is plain text: no skill tokens inside it.
    expect(segs.map((s) => ({ kind: s.kind, text: s.text }))).toEqual([
      { kind: "outcomes", text: "/outcomes new" },
      { kind: "text", text: " 把 CI p90 降到 5 分钟 /paper" },
    ]);
    expect(tokenizeComposerText("/outcomes", SAMPLE_SKILL_NAMES).map((s) => s.kind)).toEqual(["outcomes"]);
    expect(tokenizeComposerText("/outcomesx", SAMPLE_SKILL_NAMES).map((s) => s.kind)).toEqual(["text"]);

    // The harness reads plain text, never a leading slash; the turn carries the intent.
    expect(
      resolveComposerSubmitAction({ value: "/outcomes new Cut CI time", isStreaming: false, hasAttachments: false }),
    ).toEqual({ type: "submit", text: "New outcome: Cut CI time", planMode: false, skills: [], intent: "outcome_new" });
    expect(
      resolveComposerSubmitAction({ value: "/outcomes new Cut CI time", isStreaming: true, hasAttachments: false }),
    ).toEqual({ type: "steer", text: "New outcome: Cut CI time", planMode: false, skills: [], intent: "outcome_new" });
    const plain = resolveComposerSubmitAction({ value: "New outcome: typed by hand", isStreaming: false, hasAttachments: false });
    expect(plain.type === "submit" && plain.intent).toBeFalsy();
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
  test("routes `/side <question>` and `/btw <question>` to a side chat even while streaming", () => {
    expect(
      resolveComposerSubmitAction({
        value: "/btw why did the build fail?",
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "side", question: "why did the build fail?" });

    expect(
      resolveComposerSubmitAction({
        value: "/side 询问这是什么",
        isStreaming: true,
        hasAttachments: false,
      }),
    ).toEqual({ type: "side", question: "询问这是什么" });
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

describe("shouldShowComposerRunningIndicator (TON-138)", () => {
  test("a running turn always shows a running state, even with text typed", () => {
    for (const value of ["", "also check the logs", "/btw what port?"]) {
      const primaryControl = resolveComposerPrimaryControl({
        isStreaming: true,
        value,
        hasAttachments: false,
      });
      const indicator = shouldShowComposerRunningIndicator({ isStreaming: true, primaryControl });
      // Either the Stop button (empty input) or the loader beside Send (a steer typed)
      expect(primaryControl === "stop" || indicator).toBe(true);
      // ...and never both: Stop already says the turn is live
      expect(primaryControl === "stop" && indicator).toBe(false);
    }
  });

  test("an idle composer shows no running state", () => {
    const primaryControl = resolveComposerPrimaryControl({
      isStreaming: false,
      value: "hello",
      hasAttachments: false,
    });
    expect(shouldShowComposerRunningIndicator({ isStreaming: false, primaryControl })).toBe(false);
  });
});

describe("@mention segments", () => {
  const atts = [
    { id: "t", kind: "thread" as const, name: "Docs site", ref: "TH-12" },
    { id: "f", kind: "mention" as const, name: "main.go", path: "server/main.go" },
    { id: "p", kind: "pr" as const, name: "galaxia#37", ref: "https://github.com/acme/galaxia/pull/37" },
  ];
  test("old unprefixed tokens in history still split out (back-compat)", () => {
    const segs = splitMentionSegments(
      tokenizeComposerText("look at @TH-12 and @server/main.go now, not @nobody", new Set()),
      mentionTokensFromAttachments(atts),
    );
    expect(segs.map((s) => [s.kind, s.text])).toEqual([
      ["text", "look at "],
      ["mention", "@TH-12"],
      ["text", " and "],
      ["mention", "@server/main.go"],
      ["text", " now, not @nobody"],
    ]);
    expect(segs.map((s) => s.start)).toEqual([0, 8, 14, 19, 34]);
    expect(segs.filter((s) => s.kind === "mention").map((s) => (s.kind === "mention" ? s.attachmentId : ""))).toEqual(["t", "f"]);
  });
  test("prefixed tokens split out with their kind and attachment", () => {
    const sent = [
      { id: "captain:c1", kind: "captain" as const, name: "galaxia", ref: "TH-74", token: "captain:galaxia" },
      { id: "thread:t1", kind: "thread" as const, name: "Docs site", ref: "TH-12", token: "thread:TH-12" },
    ];
    const segs = splitMentionSegments(
      tokenizeComposerText("然后把 @captain:galaxia 最近做的 @thread:TH-12, ok", new Set()),
      mentionTokensFromAttachments(sent),
    );
    expect(segs.map((s) => [s.kind, s.text])).toEqual([
      ["text", "然后把 "],
      ["mention", "@captain:galaxia"],
      ["text", " 最近做的 "],
      ["mention", "@thread:TH-12"],
      ["text", ", ok"],
    ]);
    const mentions = segs.filter((s) => s.kind === "mention");
    expect(mentions.map((s) => (s.kind === "mention" ? [s.mentionKind, s.attachmentId] : []))).toEqual([
      ["captain", "captain:c1"],
      ["thread", "thread:t1"],
    ]);
  });
  test("a hand-typed @kind:value splits out only when asked, without trailing punctuation", () => {
    const text = "ask @captain:ops. and mail a@thread:x";
    expect(splitMentionSegments(tokenizeComposerText(text, new Set()), new Map()).map((s) => s.kind)).toEqual(["text"]);
    const segs = splitMentionSegments(tokenizeComposerText(text, new Set()), new Map(), { typed: true });
    expect(segs.map((s) => [s.kind, s.text])).toEqual([
      ["text", "ask "],
      ["mention", "@captain:ops"],
      ["text", ". and mail a@thread:x"],
    ]);
  });
  test("prunes mention attachments whose token was deleted", () => {
    const kept = pruneMentionAttachments("only @galaxia#37 left", atts);
    expect(kept.map((a) => a.id)).toEqual(["p"]);
  });
});
