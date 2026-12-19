import { describe, expect, test } from "bun:test";
import type { TurnAttachment } from "@galaxia/core";
import { getActiveMentionToken, splitMentionSegments, tokenizeComposerText } from "./composer-logic";
import {
  MENTION_ICON_SLOT,
  findMentions,
  isFileCardAttachment,
  isMentionAttachmentKind,
  mentionDisplayText,
  mentionKeyMap,
  mentionSlug,
  mentionWireToken,
  pruneMentionAttachments,
  toDisplayText,
  toWireText,
} from "./mention-tokens";
import {
  buildMentionRows,
  mentionAttachment,
  mentionCategoryPrefix,
  mentionInsertText,
  parseMentionQuery,
  type MentionEntity,
} from "./mention-model";

const captain: TurnAttachment = { id: "captain:c1", kind: "captain", name: "galaxia", ref: "TH-74", token: "captain:galaxia" };
const thread: TurnAttachment = { id: "thread:t1", kind: "thread", name: "Fix the login page", ref: "TH-12", token: "thread:TH-12" };
const person: TurnAttachment = { id: "person:u1", kind: "person", name: "Ada Lovelace", ref: "ada@example.com", token: "person:ada" };
const file: TurnAttachment = { id: "mention:src/app.ts", kind: "mention", name: "app.ts", path: "src/app.ts", token: "file:src/app.ts" };
const S = MENTION_ICON_SLOT;
const NB = " ";

describe("wire tokens", () => {
  test("every kind gets a short prefixed token, also for attachments saved before tokens", () => {
    expect(mentionWireToken(captain)).toBe("captain:galaxia");
    expect(mentionWireToken({ id: "captain:c2", kind: "captain", name: "Captain Ops", ref: "TH-80" })).toBe("captain:captain-ops");
    expect(mentionWireToken({ id: "thread:t", kind: "thread", name: "Docs", ref: "TH-12" })).toBe("thread:TH-12");
    expect(mentionWireToken({ id: "issue:i", kind: "issue", name: "Fix", ref: "TON-57" })).toBe("issue:TON-57");
    expect(mentionWireToken({ id: "pr:x", kind: "pr", name: "galaxia#37", ref: "https://github.com/a/galaxia/pull/37" })).toBe("pr:37");
    expect(mentionWireToken({ id: "person:u", kind: "person", name: "Ada", ref: "ada@example.com" })).toBe("person:ada");
    expect(mentionWireToken({ id: "mention:a", kind: "mention", name: "a.ts", path: "src/a.ts" })).toBe("file:src/a.ts");
    expect(mentionSlug("  运维 Bot! ")).toBe("运维-bot");
  });
});

describe("composer chips", () => {
  test("a chip shows the name without the prefix, the wire form keeps it", () => {
    expect(mentionDisplayText(captain)).toBe(`@${S}galaxia`);
    expect(mentionDisplayText(thread)).toBe(`@${S}TH-12${NB}Fix${NB}the${NB}login${NB}page`);
    expect(mentionDisplayText(person)).toBe(`@${S}Ada${NB}Lovelace`);
    const draft = `然后把 ${mentionDisplayText(captain)} 最近做的 ${mentionDisplayText(thread)} 看看`;
    const wire = toWireText(draft, [captain, thread]);
    expect(wire).toBe("然后把 @captain:galaxia 最近做的 @thread:TH-12 看看");
    expect(toDisplayText(wire, [captain, thread])).toBe(draft);
  });
  test("a rewound legacy message comes back as chips too", () => {
    const legacy: TurnAttachment = { id: "thread:t9", kind: "thread", name: "Docs", ref: "TH-9" };
    expect(toDisplayText("see @TH-9 now", [legacy])).toBe(`see @${S}TH-9${NB}Docs now`);
  });
  test("a chip with no attachment left loses its icon slot when sent", () => {
    expect(toWireText(`hi @${S}ghost there`, [])).toBe("hi @ghost there");
  });
  test("the composer splits chips out of the text, keeping offsets", () => {
    const draft = `ask ${mentionDisplayText(captain)} about ${mentionDisplayText(file)}`;
    const segs = splitMentionSegments(tokenizeComposerText(draft, new Set()), mentionKeyMap([captain, file], "composer"));
    expect(segs.map((s) => [s.kind, s.text])).toEqual([
      ["text", "ask "],
      ["mention", mentionDisplayText(captain)],
      ["text", " about "],
      ["mention", mentionDisplayText(file)],
    ]);
    expect(segs.map((s) => draft.slice(s.start, s.end))).toEqual(segs.map((s) => s.text));
  });
  test("prune keeps a mention in any of its forms and drops a deleted one", () => {
    const atts = [captain, thread, { id: "img", kind: "image" as const, name: "a.png", dataUrl: "data:x" }];
    expect(pruneMentionAttachments(`${mentionDisplayText(captain)} and @thread:TH-12`, atts).map((a) => a.id)).toEqual([
      "captain:c1",
      "thread:t1",
      "img",
    ]);
    expect(pruneMentionAttachments("nothing left", atts).map((a) => a.id)).toEqual(["img"]);
  });
  test("an email is not a mention, and the longest name wins", () => {
    const short: TurnAttachment = { id: "captain:c3", kind: "captain", name: "galaxia", ref: "TH-3", token: "captain:ton" };
    const keys = mentionKeyMap([short, captain], "message");
    expect(findMentions("mail x@captain:galaxia", keys)).toEqual([]);
    expect(findMentions("@captain:galaxia!", keys).map((m) => m.attachmentId)).toEqual(["captain:c1"]);
  });
});

describe("mentions that read the same", () => {
  const ops: TurnAttachment = { id: "captain:a", kind: "captain", name: "Ops", ref: "TH-1", token: "captain:ops" };
  const opsPerson: TurnAttachment = { id: "person:b", kind: "person", name: "Ops", ref: "ops@example.com", token: "person:ops" };
  test("each occurrence keeps its own entity", () => {
    const draft = `${mentionDisplayText(ops)} and ${mentionDisplayText(opsPerson)}`;
    expect(mentionDisplayText(ops)).toBe(mentionDisplayText(opsPerson));
    expect(toWireText(draft, [ops, opsPerson])).toBe("@captain:ops and @person:ops");
    expect(pruneMentionAttachments(draft, [ops, opsPerson]).map((a) => a.id)).toEqual(["captain:a", "person:b"]);
  });
  test("deleting one chip drops that one, not its namesake", () => {
    const left = `${mentionDisplayText(ops)} and `;
    expect(pruneMentionAttachments(left, [ops, opsPerson], "captain:a").map((a) => a.id)).toEqual(["person:b"]);
    expect(pruneMentionAttachments(left, [ops, opsPerson], "person:b").map((a) => a.id)).toEqual(["captain:a"]);
  });
  test("the same entity twice is one attachment", () => {
    const twice = `${mentionDisplayText(ops)} and ${mentionDisplayText(ops)}`;
    expect(toWireText(twice, [ops])).toBe("@captain:ops and @captain:ops");
  });
});

describe("review findings (TON-186)", () => {
  const ops: TurnAttachment = { id: "captain:o", kind: "captain", name: "ops", ref: "TH-5", token: "captain:ops" };
  const al: TurnAttachment = { id: "person:a", kind: "person", name: "Al", ref: "al@example.com", token: "person:al" };
  test("a half-typed @ops / @Al stays text (only sent tokens and old tokens of untokened attachments convert)", () => {
    expect(toDisplayText(`${mentionDisplayText(ops)} and @ops`, [ops])).toBe(`${mentionDisplayText(ops)} and @ops`);
    expect(toDisplayText("hi @Al", [al])).toBe("hi @Al");
    expect(toDisplayText("hi @captain:ops", [ops])).toBe(`hi ${mentionDisplayText(ops)}`);
  });
  test("restoring is stable: an @TH-2 inside a chip's title is not a mention", () => {
    const a: TurnAttachment = { id: "thread:a", kind: "thread", name: "see @TH-2", ref: "TH-1" };
    const b: TurnAttachment = { id: "thread:b", kind: "thread", name: "see @TH-1", ref: "TH-2" };
    const once = toDisplayText("@TH-1 and @TH-2", [a, b]);
    expect(once).toBe(`${mentionDisplayText(a)} and ${mentionDisplayText(b)}`);
    expect(toDisplayText(once, [a, b])).toBe(once);
  });
  test("typing - right after a chip keeps the mention and sends a whole token", () => {
    const draft = `${mentionDisplayText(ops)}-bot`;
    expect(pruneMentionAttachments(draft, [ops]).map((x) => x.id)).toEqual(["captain:o"]);
    expect(toWireText(draft, [ops])).toBe("@captain:ops -bot");
  });
  test("an @ inside a chip's name never reopens the picker; a real space does", () => {
    const t: TurnAttachment = { id: "thread:r", kind: "thread", name: "Reply to @bob", ref: "TH-7" };
    const draft = `see ${mentionDisplayText(t)}`;
    expect(getActiveMentionToken(draft, draft.length)).toBeNull();
    expect(getActiveMentionToken(`${draft} @bo`, draft.length + 4)).toEqual({ start: draft.length + 1, query: "bo" });
  });
});

describe("file cards", () => {
  test("mention kinds never render as file cards; real files do", () => {
    for (const kind of ["thread", "captain", "issue", "pr", "person", "flow", "outcome", "mention", "device", "subagent"]) {
      expect(isMentionAttachmentKind(kind)).toBe(true);
      expect(isFileCardAttachment({ id: kind, kind: kind as TurnAttachment["kind"], name: "galaxia" })).toBe(false);
    }
    expect(isFileCardAttachment({ id: "f", kind: "file", name: "report.pdf" })).toBe(true);
    expect(isFileCardAttachment({ id: "s", kind: "skill", name: "review" })).toBe(false);
    expect(isFileCardAttachment({ id: "i", kind: "image", name: "a.png", dataUrl: "data:x" })).toBe(false);
  });
});

describe("typed prefixes in the picker", () => {
  test("@captain: opens Captains, the rest filters it", () => {
    expect(parseMentionQuery("captain:ton")).toEqual({ category: "captains", query: "galaxia", prefixLength: 8 });
    expect(parseMentionQuery("captins:")).toEqual({ category: "captains", query: "", prefixLength: 8 });
    expect(parseMentionQuery("thread:TH-1").category).toBe("threads");
    expect(parseMentionQuery("issue:").category).toBe("issues");
    expect(parseMentionQuery("pr:3").category).toBe("prs");
    expect(parseMentionQuery("person:a").category).toBe("people");
    expect(parseMentionQuery("file:src").category).toBe("files");
    expect(parseMentionQuery("galaxia")).toEqual({ category: null, query: "galaxia", prefixLength: 0 });
    expect(parseMentionQuery("http:x").category).toBeNull();
    expect(mentionCategoryPrefix("captains")).toBe("captain:");
    expect(mentionCategoryPrefix("people")).toBe("person:");
  });
  test("the filtered picker lists only that category", () => {
    const ent = (category: MentionEntity["category"], label: string, token: string): MentionEntity => ({
      key: `${category}:${token}`,
      category,
      label,
      token,
      attachment: { id: `${category}:${token}`, kind: category === "captains" ? "captain" : "thread", name: label, ref: token },
    });
    const { category, query } = parseMentionQuery("captain:ton");
    const rows = buildMentionRows({
      query,
      category,
      entities: { captains: [ent("captains", "galaxia", "galaxia"), ent("captains", "Ops", "ops")], threads: [ent("threads", "galaxia thread", "TH-1")] },
    });
    expect(rows.map((r) => (r.kind === "entity" ? r.entity.label : r.kind))).toEqual(["galaxia"]);
  });
  test("picking inserts the chip and attaches the prefixed token (also for old recents)", () => {
    const recent: MentionEntity = {
      key: "captains:c1",
      category: "captains",
      label: "galaxia",
      token: "TH-74",
      attachment: { id: "captain:c1", kind: "captain", name: "galaxia", ref: "TH-74" },
    };
    expect(mentionInsertText(recent)).toBe(`@${S}galaxia `);
    expect(mentionAttachment(recent).token).toBe("captain:galaxia");
  });
});
