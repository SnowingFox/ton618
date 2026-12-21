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

const PLATFORM: PlatformAdapter = {
  isDesktop: false,
  os: "web",
  apiBaseUrl: "http://127.0.0.1:18618",
  wsBaseUrl: "ws://127.0.0.1:18618",
  openExternal: () => undefined,
};

const VIEWER: AuthMe = {
  kind: "user",
  workspaceId: "ws-1",
  activeWorkspaceId: "ws-1",
  userId: "u-owner",
  name: "Owner",
  role: "owner",
  signedIn: true,
};

const CAPTAIN_ROOM: ChatRoom = {
  members: [{ userId: "u-owner", name: "Owner", owner: true }],
  viewerId: "u-owner",
  captain: { id: "cap-74", name: "ton618" },
};

const WORKSTREAM_ROOM: ChatRoom = {
  members: [
    { userId: "u-owner", name: "Owner", owner: true },
    { userId: "u-bob", name: "Bob" },
  ],
  viewerId: "u-owner",
  captain: { id: "cap-74", name: "Devices workstream" },
};

const TH2783: MessageSource = {
  kind: "thread",
  threadId: "901f4fd5",
  threadCode: "TH-2783",
  title: "Security & code review: PR #294",
};

const HUMAN = "我看这些节点流转的也不是很及时啊，咋回事";
const CREW = '[message from TH-2783 "Security & code review: PR #294"]\nPR #294 head daee70ee is CONFLICTING against main.';
const IMG = {
  id: "att-img37",
  kind: "image" as const,
  name: "image.png",
  mimeType: "image/png",
  dataUrl: "/api/threads/cap-74/attachments/att-img37",
};

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(element: React.ReactElement, room: ChatRoom | null): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={PLATFORM} autoConnectWorkspaceEvents={false}>
          <TooltipProvider>
            <Seed entries={[[queryKeys.auth.me(), VIEWER]]} />
            <ChatRoomContext.Provider value={room}>{element}</ChatRoomContext.Provider>
          </TooltipProvider>
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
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

const TEXT_BEFORE: ChatBlock = {
  id: "blk-text-1",
  turnId: TURN.id,
  seq: 1,
  kind: "text",
  content: "Wave-1 merge and deploy in progress.",
  createdAt: "2026-12-21T10:21:00Z",
};

function steer(over: Partial<SteerBlock>): SteerBlock {
  return {
    id: "steer-x",
    turnId: TURN.id,
    seq: 2,
    kind: "steer",
    text: "",
    createdAt: "2026-12-21T10:23:40Z",
    ...over,
  };
}

/** The coalesced block TH-74 turn 1aa789fa has in the live DB (historical, pre-fix server). */
const COALESCED = steer({
  id: "steer-5e0503c8",
  steerId: "5e0503c8",
  mergedSteerIds: ["c331c4d0", "5e0503c8"],
  text: `${HUMAN}\n\n${CREW}`,
  steerText: `${HUMAN}\n\n${CREW}`,
  source: TH2783,
  attachments: [IMG],
});

/** What the fixed server writes for the same moment: two steer blocks. */
const OWNER_STEER = steer({ id: "steer-own", steerId: "own", seq: 2, text: HUMAN, steerText: HUMAN, attachments: [IMG] });
const CREW_STEER = steer({ id: "steer-crew", steerId: "crew", seq: 3, text: CREW, steerText: CREW, source: TH2783 });

function ownerBubbleBeforeCrewRow(html: string): void {
  const human = html.indexOf(HUMAN);
  const image = html.indexOf('data-slot="attachment-thumbnail"');
  const crewRow = html.indexOf('data-slot="inbound-message"');
  expect(human).toBeGreaterThan(-1);
  expect(image).toBeGreaterThan(-1);
  expect(crewRow).toBeGreaterThan(-1);
  // The owner's text is a visible message bubble, not hidden inside the crew row's hover card.
  expect(html).toContain('data-slot="turn-steer-message"');
  expect(human).toBeLessThan(crewRow);
  expect(image).toBeLessThan(crewRow);
  expect(html).toContain("Message from");
  expect(html).toContain("TH-2783");
  // The crew body stays folded into its hover card (quiet row), never printed in the transcript.
  expect(html).not.toContain("is CONFLICTING against main");
}

describe("TON-332: an owner steer is never swallowed by a crew message", () => {
  for (const [layout, room] of [
    ["Captain chat", CAPTAIN_ROOM],
    ["Workstream chat", WORKSTREAM_ROOM],
    ["transcript", null],
  ] as const) {
    test(`${layout}: historical coalesced block shows the owner's text + image, then the crew row`, () => {
      const html = render(<TurnView threadId="cap-74" turn={TURN} blocks={[TEXT_BEFORE, COALESCED]} isActiveTurn />, room);
      ownerBubbleBeforeCrewRow(html);
    });

    test(`${layout}: live owner steer + crew steer render as a bubble with the image and a quiet row`, () => {
      const html = render(
        <TurnView threadId="cap-74" turn={TURN} blocks={[TEXT_BEFORE, OWNER_STEER, CREW_STEER]} isActiveTurn />,
        room,
      );
      ownerBubbleBeforeCrewRow(html);
      if (room) expect(html).toContain('data-mine="true"');
    });
  }

  test("a pure crew steer still renders as the one-line Message from row", () => {
    const html = render(<TurnView threadId="cap-74" turn={TURN} blocks={[TEXT_BEFORE, CREW_STEER]} isActiveTurn />, CAPTAIN_ROOM);
    expect(html).toContain('data-slot="inbound-message"');
    expect(html).toContain("Message from");
    expect(html).toContain("TH-2783");
    expect(html).not.toContain('data-slot="turn-steer-message"');
    expect(html).not.toContain("is CONFLICTING against main");
  });
});
