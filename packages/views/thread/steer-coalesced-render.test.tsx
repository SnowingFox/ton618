import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  type AuthMe,
  type ChatBlock,
  type MessageSource,
  type PlatformAdapter,
  type SteerBlock,
  type TurnRecord,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, type ChatRoom } from "../workstreams/chat-presentation";
import { TurnView } from "./turn-view";

// TON-332. New steers are one block each with their own sender (`source`, or `fromPerson` for a
// person). Blocks folded before the fix mix several senders under one source, and nothing stored
// says where one message ends: they render as ONE neutral, visible group with all their text and
// attachments, never as a guessed person bubble and never as a one-line inbound row.

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};
const VIEWER: AuthMe = { kind: "user", workspaceId: "ws-1", activeWorkspaceId: "ws-1", userId: "u-owner", name: "Owner", role: "owner", signedIn: true };
const CAPTAIN_ROOM: ChatRoom = { members: [{ userId: "u-owner", name: "Owner", owner: true }], viewerId: "u-owner", captain: { id: "cap-74", name: "ton618" } };
const WORKSTREAM_ROOM: ChatRoom = {
  members: [
    { userId: "u-owner", name: "Owner", owner: true },
    { userId: "u-bob", name: "Bob" },
  ],
  viewerId: "u-owner",
  captain: { id: "cap-74", name: "Devices workstream" },
};
const LAYOUTS = [
  ["Captain chat", CAPTAIN_ROOM],
  ["Workstream chat", WORKSTREAM_ROOM],
  ["transcript", null],
] as const;

const thread = (code: string, title = "Review"): MessageSource => ({ kind: "thread", threadId: `id-${code}`, threadCode: code, title });
const crew = (code: string, ...paragraphs: string[]) => `[message from ${code} "Review"]\n${paragraphs.join("\n\n")}`;
const img = (id: string) => ({ id, kind: "image" as const, name: `${id}.png`, mimeType: "image/png", dataUrl: `/api/threads/cap-74/attachments/${id}` });

const HUMAN = "我看这些节点流转的也不是很及时啊，咋回事";

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

const TURN: TurnRecord = {
  id: "turn-1aa789fa",
  threadId: "cap-74",
  turnIndex: 7,
  userMessage: "Ship wave 1",
  senderUserId: "u-owner",
  harness: "claude-code",
  modelKey: "claude-opus-5-5",
  routeId: "official",
  status: "running",
  startedAt: "2026-12-21T10:20:00Z",
};
const TEXT_BEFORE: ChatBlock = { id: "blk-text-1", turnId: TURN.id, seq: 1, kind: "text", content: "Wave-1 merge in progress.", createdAt: "2026-12-21T10:21:00Z" };

function steer(over: Partial<SteerBlock>): SteerBlock {
  return { id: "steer-x", turnId: TURN.id, seq: 2, kind: "steer", text: "", createdAt: "2026-12-21T10:23:40Z", ...over };
}
function folded(text: string, over: Partial<SteerBlock> = {}): SteerBlock {
  return steer({ id: "steer-fold", steerId: "fold", mergedSteerIds: ["a", "fold"], text, steerText: text, ...over });
}

function render(blocks: ChatBlock[], room: ChatRoom | null, turn: TurnRecord = TURN): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={[[queryKeys.auth.me(), VIEWER]]} />
            <ChatRoomContext.Provider value={room}>
              <TurnView threadId="cap-74" turn={turn} blocks={[TEXT_BEFORE, ...blocks]} isActiveTurn />
            </ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

const count = (html: string, needle: string) => html.split(needle).length - 1;
const GROUP = 'data-slot="steer-received-group"';
const BUBBLE = 'data-slot="turn-steer-message"';
const ROW = 'data-slot="inbound-message"';
const THUMB = 'data-slot="attachment-thumbnail"';

/** The transcript after the turn's own prompt and first reply, i.e. where steers render. */
function steerArea(html: string): string {
  const at = html.indexOf("Wave-1 merge in progress.");
  expect(at).toBeGreaterThan(-1);
  return html.slice(at);
}

/** Everything in `texts` is visible, in order, inside one neutral group; nothing is attributed. */
function expectNeutralGroup(full: string, texts: string[], images: number): void {
  const html = steerArea(full);
  expect(count(html, GROUP)).toBe(1);
  expect(html).not.toContain(BUBBLE);
  expect(html).not.toContain(ROW);
  expect(html).not.toContain('data-mine="true"');
  const group = html.slice(html.indexOf(GROUP));
  let at = 0;
  for (const t of texts) {
    const i = group.indexOf(t, at);
    expect(i).toBeGreaterThan(-1);
    at = i + t.length;
  }
  expect(count(group, THUMB)).toBe(images);
}

const esc = (s: string) => s.replace(/&/g, "&amp;").replace(/"/g, "&quot;").replace(/</g, "&lt;").replace(/>/g, "&gt;");

describe("TON-332: historical folded steers render as one neutral group", () => {
  for (const [layout, room] of LAYOUTS) {
    test(`${layout}: TH-74 1aa789fa (owner text + image, then TH-2783) shows everything, attributes nothing`, () => {
      const html = render([folded(`${HUMAN}\n\n${crew("TH-2783", "PR #294 is CONFLICTING.")}`, { source: thread("TH-2783"), attachments: [img("img37")] })], room);
      expectNeutralGroup(html, [HUMAN, esc('[message from TH-2783 "Review"]'), "PR #294 is CONFLICTING."], 1);
      expect(html).toContain("Messages received together");
    });

    test(`${layout}: H1 crew / owner / two-paragraph crew never shows crew prose as the owner`, () => {
      const text = [crew("TH-1", "first report"), "owner says hi", crew("TH-2", "second report para 1", "second report para 2")].join("\n\n");
      const html = render([folded(text, { mergedSteerIds: ["a", "b", "c"], source: thread("TH-2"), attachments: [img("own")], intent: "outcome_new", replyTo: { turnId: "t0", messageKey: "user", preview: "older" } as SteerBlock["replyTo"] })], room);
      expectNeutralGroup(html, ["first report", "owner says hi", "second report para 1", "second report para 2"], 1);
      // Block-level command and reply can't be attributed to one message in the group.
      expect(html).not.toContain('data-slot="turn-reply-header"');
      expect(html).not.toContain('data-slot="outcome-command-token"');
    });

    test(`${layout}: H1 crew report then a two-paragraph owner message keeps both owner paragraphs visible`, () => {
      const text = [crew("TH-2723", "PR #190 review complete."), "哦对了，这个看不见啊", "挡住了"].join("\n\n");
      expectNeutralGroup(render([folded(text, { source: thread("TH-2723") })], room), ["PR #190 review complete.", "哦对了，这个看不见啊", "挡住了"], 0);
    });

    test(`${layout}: H1 the same fold without a stored source is still neutral`, () => {
      const text = [crew("TH-2723", "PR #190 review complete."), "哦对了", "挡住了"].join("\n\n");
      expectNeutralGroup(render([folded(text)], room), ["PR #190 review complete.", "哦对了", "挡住了"], 0);
    });

    test(`${layout}: H2 an image-only owner steer folded with a crew report keeps its thumbnail visible`, () => {
      const html = render([folded(crew("TH-2783", "PR #294 is CONFLICTING."), { source: thread("TH-2783"), attachments: [img("only")] })], room);
      expectNeutralGroup(html, ["PR #294 is CONFLICTING."], 1);
    });

    test(`${layout}: H2 two owner messages around a crew report show both images once, unassigned`, () => {
      const text = ["first owner", crew("TH-5", "report"), "second owner"].join("\n\n");
      const html = render([folded(text, { mergedSteerIds: ["a", "b", "c"], source: thread("TH-5"), attachments: [img("one"), img("two")] })], room);
      expectNeutralGroup(html, ["first owner", "report", "second owner"], 2);
    });

    test(`${layout}: M1 TH-123 + TH-12 fold never hands TH-12's source to the TH-123 message`, () => {
      const text = [crew("TH-123", "from one-two-three"), crew("TH-12", "from twelve")].join("\n\n");
      const html = render([folded(text, { source: thread("TH-12") })], room);
      expectNeutralGroup(html, [esc('[message from TH-123 "Review"]'), "from one-two-three", esc('[message from TH-12 "Review"]'), "from twelve"], 0);
    });
  }
});

describe("TON-332: sender comes from stored data, not from text shape", () => {
  for (const [layout, room] of LAYOUTS) {
    test(`${layout}: M2 a person's steer that starts with a copied header is their bubble, text and image visible`, () => {
      const text = `${crew("TH-9", "copied report")}\n\nwhy did this happen?`;
      const html = render([steer({ id: "steer-own", steerId: "own", text, steerText: text, fromPerson: true, attachments: [img("own")] })], room);
      expect(count(html, BUBBLE)).toBe(1);
      expect(html).not.toContain(ROW);
      expect(html).not.toContain(GROUP);
      expect(html).toContain("copied report");
      expect(html).toContain("why did this happen?");
      expect(count(html, THUMB)).toBe(1);
    });

    test(`${layout}: M2 v2 a direct agent steer next to the owner's is the agent's row, never "mine"`, () => {
      const agentSrc: MessageSource = { kind: "thread", threadId: "crew-77", threadCode: "TH-77", title: "Build checks" };
      const html = render(
        [
          steer({ id: "steer-own", steerId: "own", seq: 2, text: "fix the sidebar", steerText: "fix the sidebar", fromPerson: true }),
          steer({ id: "steer-agent", steerId: "agent", seq: 3, text: "Checking build output", steerText: "Checking build output", source: agentSrc }),
        ],
        room,
      );
      const area = steerArea(html);
      expect(count(area, BUBBLE)).toBe(1);
      expect(count(area, ROW)).toBe(1);
      expect(area.indexOf("fix the sidebar")).toBeLessThan(area.indexOf(ROW));
      // The agent's text lives in its row's hover card, not in an owner bubble.
      expect(area.slice(area.indexOf(BUBBLE), area.indexOf(ROW))).not.toContain("Checking build output");
      expect(area).toContain("TH-77");
      if (room) expect(count(area, 'data-mine="true"')).toBe(1);
    });

    test(`${layout}: M2 a source-free [outcome] notification (metadata lost on a peer) is neutral, not the owner's`, () => {
      const text = "[outcome] Track goal approved for OC-3";
      const html = render([steer({ id: "steer-oc", steerId: "oc", text, steerText: text })], room);
      expectNeutralGroup(html, ["Track goal approved for OC-3"], 0);
    });

    test(`${layout}: live owner steer + crew steer render as the owner's bubble with the image and a quiet row`, () => {
      const html = render(
        [
          steer({ id: "steer-own", steerId: "own", seq: 2, text: HUMAN, steerText: HUMAN, fromPerson: true, attachments: [img("img37")] }),
          steer({ id: "steer-crew", steerId: "crew", seq: 3, text: crew("TH-2783", "PR #294 is CONFLICTING."), source: thread("TH-2783") }),
        ],
        room,
      );
      expect(count(html, BUBBLE)).toBe(1);
      expect(count(html, ROW)).toBe(1);
      expect(html).not.toContain(GROUP);
      expect(html.indexOf(HUMAN)).toBeLessThan(html.indexOf(ROW));
      expect(count(html, THUMB)).toBe(1);
      expect(html).not.toContain("PR #294 is CONFLICTING.");
      if (room) expect(steerArea(html)).toContain('data-mine="true"');
    });

    test(`${layout}: a legacy plain owner steer (no source, no mark) stays the owner's bubble`, () => {
      const html = render([steer({ id: "steer-old", text: "fix the sidebar", steerText: "fix the sidebar", attachments: [img("old")] })], room);
      expect(count(html, BUBBLE)).toBe(1);
      expect(count(html, THUMB)).toBe(1);
      expect(html).not.toContain(GROUP);
    });
  }

  test("a pure crew steer still renders as the one-line Message from row", () => {
    const html = render([steer({ id: "steer-crew", steerId: "crew", text: crew("TH-2783", "body"), source: thread("TH-2783") })], CAPTAIN_ROOM);
    expect(count(html, ROW)).toBe(1);
    expect(html).toContain("Message from");
    expect(html).not.toContain(BUBBLE);
    expect(html).not.toContain(GROUP);
  });
});

describe("TON-332 M3: text-only turn.steers get the same treatment", () => {
  const noBlocks = (steers: string[]): TurnRecord => ({ ...TURN, steers });
  for (const [layout, room] of LAYOUTS) {
    test(`${layout}: crew-first combined entry keeps the trailing owner text visible`, () => {
      const html = render([], room, noBlocks([`${crew("TH-7", "report")}\n\nowner follow-up`]));
      expectNeutralGroup(html, ["report", "owner follow-up"], 0);
    });

    test(`${layout}: owner-first combined entry never prints the crew report as the owner's bubble`, () => {
      const html = render([], room, noBlocks([`owner first\n\n${crew("TH-7", "report")}`]));
      expectNeutralGroup(html, ["owner first", "report"], 0);
    });

    test(`${layout}: a plain legacy steer string is still the owner's bubble`, () => {
      const html = render([], room, noBlocks(["plain owner note"]));
      expect(count(html, BUBBLE)).toBe(1);
      expect(html).not.toContain(GROUP);
    });
  }
});

describe("TON-332 H3: folded steers rebuilt from events (no stored block) stay a neutral group", () => {
  // What GET /threads/{id}, the tail window and a history page return for an event-only steer
  // once the server keeps mergedSteerIds on the rebuilt block.
  const rebuilt = (path: string) =>
    steer({
      id: `steer-b-${path}`,
      steerId: "b",
      mergedSteerIds: ["a", "b"],
      text: '[message from TH-12 "Review"]\nreport\n\nCheck the screenshot',
      steerText: '[message from TH-12 "Review"]\nreport\n\nCheck the screenshot',
      source: thread("TH-12"),
      attachments: [img("shot")],
    });
  for (const path of ["full detail", "window", "history page"]) {
    for (const [layout, room] of LAYOUTS) {
      test(`${path} · ${layout}: owner text and screenshot stay visible`, () => {
        expectNeutralGroup(render([rebuilt(path)], room), ["report", "Check the screenshot"], 1);
      });
    }
  }
});
