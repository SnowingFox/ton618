import { describe, expect, test } from "bun:test";
import type { MessageSource, SteerBlock } from "@ton618/core";
import { hidesPersonText, splitCoalescedSteer, startsWithInboundHeader } from "./coalesced-steer-model";
import { resolveInboundMessage } from "./inbound-message";

const IMG = {
  id: "att-065e0087",
  kind: "image" as const,
  name: "image.png",
  mimeType: "image/png",
  dataUrl: "/api/threads/cap/attachments/att-065e0087",
  drivePath: "owner/2026-12-21/image-37.png",
};

const TH2783: MessageSource = {
  kind: "thread",
  threadId: "901f4fd5",
  threadCode: "TH-2783",
  title: "Security & code review: PR #294 Projects, Probe, Folder & Binary Resolve (TON-323, GPT-6.3 Astra xhigh)",
};

const HUMAN = "我看这些节点流转的也不是很及时啊，咋回事";
const CREW =
  '[message from TH-2783 "Security & code review: PR #294 Projects, Probe, Folder & Binary Resolve (TON-323, GPT-6.3 Astra xhigh)"]\n' +
  "PR #294 head daee70ee is CONFLICTING against main 9dc78868. Read-only verification of the 13 fixes continues.";

/** The block the live server wrote for TH-74 turn 1aa789fa (steer-5e0503c8). */
const TH74_BLOCK: SteerBlock = {
  id: "steer-5e0503c8",
  turnId: "1aa789fa",
  seq: 391971,
  kind: "steer",
  steerId: "5e0503c8",
  mergedSteerIds: ["c331c4d0", "5e0503c8"],
  text: `${HUMAN}\n\n${CREW}`,
  steerText: `${HUMAN}\n\n${CREW}`,
  source: TH2783,
  attachments: [IMG],
  createdAt: "2026-12-21T10:23:40Z",
};

describe("splitCoalescedSteer (TON-332)", () => {
  test("TH-74 1aa789fa: the owner's text and image come back as their own message before the crew row", () => {
    const parts = splitCoalescedSteer(TH74_BLOCK);
    expect(parts).toHaveLength(2);
    expect(parts[0]).toMatchObject({ origin: "person", text: HUMAN, source: undefined });
    expect(parts[0]!.attachments).toEqual([IMG]);
    expect(parts[1]).toMatchObject({ origin: "inbound", text: CREW, source: TH2783 });
    expect(parts[1]!.attachments).toEqual([]);
    expect(resolveInboundMessage(parts[0]!.text, parts[0]!.source)).toBeNull();
    expect(resolveInboundMessage(parts[1]!.text, parts[1]!.source)).toMatchObject({ kind: "thread", threadCode: "TH-2783" });
  });

  test("a pure crew message stays one inbound part", () => {
    const parts = splitCoalescedSteer({ ...TH74_BLOCK, mergedSteerIds: undefined, text: CREW, steerText: CREW, attachments: [] });
    expect(parts).toEqual([{ key: "steer-5e0503c8:0", origin: "inbound", text: CREW, source: TH2783, attachments: [] }]);
  });

  test("a plain owner steer stays one person part, even when it quotes a header mid-text", () => {
    const text = `see this\n\n[message from TH-9 "x"]\nquoted by me`;
    const parts = splitCoalescedSteer({ id: "s", text, steerText: text, attachments: [IMG] });
    expect(parts).toEqual([{ key: "s:0", origin: "person", text, source: undefined, attachments: [IMG] }]);
  });

  test("owner text after a crew update is the owner's (crew updates are one paragraph)", () => {
    const crewUpdate = '[crew update]\n- TH-2781 "Workstreams" [completed] TON-327 in_review (branch: ton618/ton-327)';
    const parts = splitCoalescedSteer({
      id: "b",
      text: `这种黑色的遮罩应该是全屏的吧= =\n\n${crewUpdate}`,
      mergedSteerIds: ["a", "b"],
      source: { kind: "crew_update", items: [] },
      attachments: [IMG],
    });
    expect(parts.map((p) => p.origin)).toEqual(["person", "inbound"]);
    expect(parts[0]!.attachments).toEqual([IMG]);
    expect(parts[1]!.source?.kind).toBe("crew_update");
  });

  test("a folded block that starts with a crew message hands the trailing owner paragraph back", () => {
    const text = '[message from TH-2723 "Security review"]\nPR #190 review complete.\n\n哦对了，这个看不见啊，挡住了';
    const parts = splitCoalescedSteer({ id: "x", text, mergedSteerIds: ["c", "x"], source: { kind: "thread", threadCode: "TH-2723" }, attachments: [IMG] });
    expect(parts.map((p) => [p.origin, p.text])).toEqual([
      ["inbound", '[message from TH-2723 "Security review"]\nPR #190 review complete.'],
      ["person", "哦对了，这个看不见啊，挡住了"],
    ]);
    expect(parts[1]!.attachments).toEqual([IMG]);
    expect(parts[0]!.source?.threadCode).toBe("TH-2723");
  });

  test("five folded steers: owner, crew update, a multi-paragraph crew message, owner, crew update", () => {
    const crew = (n: string) => `[crew update]\n- TH-${n} "x" [completed]`;
    const text = [
      "我们也加个 preview 功能吧",
      crew("2713"),
      '[message from TH-2724 "Ship"]\nShipped origin/main.\n\n1. Public prod ok.\n\n2. Local checkout ok.',
      "地址是 domain/sandbox-preview/xxxxxxxxxxxxx",
      crew("2724"),
    ].join("\n\n");
    const parts = splitCoalescedSteer({ id: "f", text, mergedSteerIds: ["1", "2", "3", "4", "5"], source: { kind: "crew_update", items: [] } });
    expect(parts.map((p) => p.origin)).toEqual(["person", "inbound", "inbound", "person", "inbound"]);
    expect(parts[2]!.text).toBe('[message from TH-2724 "Ship"]\nShipped origin/main.\n\n1. Public prod ok.\n\n2. Local checkout ok.');
    expect(parts[3]!.text).toBe("地址是 domain/sandbox-preview/xxxxxxxxxxxxx");
    // The block's crew_update source names one crew update; the first matching part takes it.
    expect(parts.filter((p) => p.source).length).toBe(1);
  });

  test("a folded wake-up + crew message stays two inbound rows", () => {
    const text = '[wake-up] Reminder you set 10m ago\n巡检 Wave-1\n\n[message from TH-2784 "Review"]\nPR #296 HOLD.';
    const parts = splitCoalescedSteer({ id: "w", text, mergedSteerIds: ["w1", "w2"], source: { kind: "thread", threadCode: "TH-2784" } });
    expect(parts.map((p) => p.origin)).toEqual(["inbound", "inbound"]);
    expect(parts[0]!.source).toBeUndefined();
    expect(resolveInboundMessage(parts[0]!.text)?.kind).toBe("timer");
    expect(parts[1]!.source?.threadCode).toBe("TH-2784");
  });
});

describe("inbound markers are anchored at the start (TON-332)", () => {
  test("startsWithInboundHeader only matches a header line at the start", () => {
    expect(startsWithInboundHeader(CREW)).toBe(true);
    expect(startsWithInboundHeader("[crew update]\n- TH-1")).toBe(true);
    expect(startsWithInboundHeader("[wake-up] Reminder you set 1h ago")).toBe(true);
    expect(startsWithInboundHeader("[via lark · conversation c-1 · from Alice · Ops]\nhi")).toBe(true);
    expect(startsWithInboundHeader(`${HUMAN}\n\n${CREW}`)).toBe(false);
    expect(startsWithInboundHeader("[wip] notes")).toBe(false);
  });

  test("resolveInboundMessage never turns a person's leading text into a crew row", () => {
    expect(hidesPersonText(TH74_BLOCK.text, TH2783)).toBe(true);
    expect(resolveInboundMessage(TH74_BLOCK.text, TH2783)).toBeNull();
    expect(resolveInboundMessage(TH74_BLOCK.text)).toBeNull();
    // A pure crew message still resolves to the quiet row.
    expect(resolveInboundMessage(CREW, TH2783)).toMatchObject({ kind: "thread", threadCode: "TH-2783" });
    // A source without any header (outcome decisions, legacy) is still inbound.
    expect(resolveInboundMessage("Track goal approved", { kind: "outcome", metric: "CI p90" })?.kind).toBe("outcome");
  });
});
