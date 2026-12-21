import { describe, expect, test } from "bun:test";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { MemoryRouter } from "react-router-dom";
import {
  CoreProvider,
  queryKeys,
  useCore,
  type AuthMe,
  type PlatformAdapter,
  type Thread,
  type WorkstreamCard,
} from "@ton618/core";
import { chatRouteKindFromPathname } from "../navigation";
import { WebNavigationProvider } from "../navigation/web";
import { ChatRoomContext, ChatPersonAvatar, type ChatRoom } from "../workstreams/chat-presentation";
import { useWorkstreamChatRoom } from "../workstreams/use-chat-room";
import { ChatTranscriptSkeleton, ConversationSkeleton } from "./chat-transcript-skeleton";
import {
  peekCachedThread,
  resolveThreadLayoutShape,
  useThreadLayoutShape,
  type ChatRouteKind,
} from "./thread-layout-shape";

const STUB_PLATFORM: PlatformAdapter = {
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
  userId: "u-ana",
  name: "Ana Ruiz",
  role: "owner",
  signedIn: true,
};

const BASE: Thread = {
  id: "thr-1",
  workspaceId: "ws-1",
  targetId: "local",
  cwd: "/tmp",
  title: "Atlas",
  harness: "claude-code",
  modelKey: "claude-opus-5-5",
  routeId: "default",
  effort: "high",
  status: "idle",
  createdByUserId: "u-ana",
  createdAt: "2026-12-21T09:00:00Z",
  updatedAt: "2026-12-21T10:00:00Z",
  lastActivityAt: "2026-12-21T10:00:00Z",
};
const CAPTAIN: Thread = { ...BASE, isCaptain: true };
const WORKSTREAM: Thread = { ...BASE, id: "ws-thr", title: "Checkout", isCaptain: true, captainKind: "workstream" };
const PLAIN: Thread = { ...BASE, id: "plain", title: "Fix tests", isCaptain: false };

function Seed({ entries }: { entries: Array<[readonly unknown[], unknown]> }): null {
  const { queryClient } = useCore();
  for (const [key, data] of entries) queryClient.setQueryData(key, data);
  return null;
}

function render(element: React.ReactElement, entries: Array<[readonly unknown[], unknown]> = []): string {
  return renderToStaticMarkup(
    <MemoryRouter>
      <WebNavigationProvider>
        <CoreProvider platform={STUB_PLATFORM} autoConnectWorkspaceEvents={false}>
          <Seed entries={[[queryKeys.auth.me(), VIEWER], ...entries]} />
          {element}
        </CoreProvider>
      </WebNavigationProvider>
    </MemoryRouter>,
  );
}

/** What the page would draw for a thread id + route with only the caches seeded (no detail yet). */
function ShapeProbe({ threadId, routeKind }: { threadId: string; routeKind: ChatRouteKind | null }) {
  const shape = useThreadLayoutShape(threadId, undefined, undefined, routeKind);
  const room = useWorkstreamChatRoom(shape);
  return (
    <div
      data-chat={String(shape.chat)}
      data-workstream={String(shape.workstream)}
      data-room={room ? room.captain.name : "none"}
      data-pending={String(Boolean(room?.membersPending))}
    />
  );
}

describe("Cold load decides the chat layout from the first frame (TON-345)", () => {
  test("route kind comes from the path; static /captains pages and threads are not chat routes", () => {
    expect(chatRouteKindFromPathname("/workstreams/abc")).toBe("workstream");
    expect(chatRouteKindFromPathname("/captains/abc?x=1")).toBe("captain");
    expect(chatRouteKindFromPathname("/bots/abc")).toBe("bot");
    expect(chatRouteKindFromPathname("/captains/outcomes")).toBeNull();
    expect(chatRouteKindFromPathname("/threads/abc")).toBeNull();
  });

  test("the loaded thread decides; before it loads the route decides; else a record in memory", () => {
    // Detail loaded: its kind wins over the route (the route redirects on a mismatch).
    expect(resolveThreadLayoutShape({ thread: PLAIN, routeKind: "captain" }).chat).toBe(false);
    expect(resolveThreadLayoutShape({ thread: WORKSTREAM }).workstream).toBe(true);
    // Nothing loaded: the route alone.
    expect(resolveThreadLayoutShape({ routeKind: "workstream" })).toMatchObject({ chat: true, workstream: true });
    expect(resolveThreadLayoutShape({ routeKind: "captain" })).toMatchObject({ chat: true, workstream: false });
    // Legacy /bots: chat, kind from memory.
    expect(resolveThreadLayoutShape({ routeKind: "bot", cached: WORKSTREAM }).workstream).toBe(true);
    // /threads/:id with a captain in memory (stream hydrated from a snapshot, or a list).
    expect(resolveThreadLayoutShape({ hydrated: CAPTAIN }).chat).toBe(true);
    expect(resolveThreadLayoutShape({ cached: PLAIN }).chat).toBe(false);
    expect(resolveThreadLayoutShape({}).chat).toBe(false);
  });

  test("a captain card, workstream card or thread list in the cache is found by id", () => {
    const card = { ...WORKSTREAM, crewCount: 0, openCrewCount: 0, needsYou: false, members: [] } as WorkstreamCard;
    function Peek({ id }: { id: string }) {
      const { queryClient } = useCore();
      return <div data-hit={peekCachedThread(queryClient, id)?.title ?? "none"} />;
    }
    const html = render(
      <>
        <Peek id="ws-thr" />
        <Peek id="plain" />
        <Peek id="missing" />
      </>,
      [
        [queryKeys.workstreams.all, [card]],
        [queryKeys.threads.list({ archived: false }), [PLAIN]],
      ],
    );
    expect(html).toContain('data-hit="Checkout"');
    expect(html).toContain('data-hit="Fix tests"');
    expect(html).toContain('data-hit="none"');
  });

  test("on /workstreams/:id with nothing loaded the room exists at once, members pending", () => {
    const html = render(<ShapeProbe threadId="ws-thr" routeKind="workstream" />);
    expect(html).toContain('data-chat="true"');
    expect(html).toContain('data-workstream="true"');
    expect(html).toContain('data-room="Captain"');
    expect(html).toContain('data-pending="true"');
  });

  test("a workstream card in the list cache names the room and fills its members before the detail", () => {
    const card = {
      ...WORKSTREAM,
      crewCount: 0,
      openCrewCount: 0,
      needsYou: false,
      members: [{ userId: "u-ana", name: "Ana Ruiz", owner: true }],
    } as WorkstreamCard;
    const html = render(<ShapeProbe threadId="ws-thr" routeKind="workstream" />, [
      [queryKeys.workstreams.all, [card]],
    ]);
    expect(html).toContain('data-room="Checkout"');
    expect(html).toContain('data-pending="false"');
  });

  test("/threads/:id of a captain known from the captain list draws as chat; a plain thread does not", () => {
    const captainCard = { ...CAPTAIN, crewCount: 0, openCrewCount: 0, needsYou: false };
    const html = render(
      <>
        <ShapeProbe threadId="thr-1" routeKind={null} />
        <ShapeProbe threadId="plain" routeKind={null} />
      </>,
      [[queryKeys.captains.all, [captainCard]]],
    );
    expect(html).toContain('data-room="Atlas"');
    expect(html).toContain('data-room="none"');
  });

  test("a teammate not known yet draws a same-size placeholder face, never 'Former member'", () => {
    const room: ChatRoom = { members: [], membersPending: true, viewerId: "u-ana", captain: { id: "c", name: "C" } };
    const html = renderToStaticMarkup(
      <ChatRoomContext.Provider value={room}>
        <ChatPersonAvatar person={{ userId: "u-mira", name: "Former member", isYou: false }} size={24} className="size-6" />
      </ChatRoomContext.Provider>,
    );
    expect(html).toContain('data-slot="chat-person-pending"');
    expect(html).toContain("width:24px");
    expect(html).not.toContain("Former member");
  });

  test("the chat skeleton has the chat row shape; the overlay picks it inside a chat room", () => {
    const html = renderToStaticMarkup(<ChatTranscriptSkeleton />);
    expect(html).toContain('data-slot="chat-transcript-skeleton"');
    // Same column and insets as TranscriptList.
    expect(html).toContain("max-w-[var(--conversation-width,740px)]");
    expect(html).toContain("px-3 sm:px-5");
    // Chat rows: avatar column grid, right-aligned own bubble, 77% bubble cap.
    expect(html).toContain("grid-cols-[1.5rem_minmax(0,1fr)]");
    expect(html).toContain("rounded-br-md");
    expect(html).toContain("max-w-[77%]");
    expect(html).not.toContain('data-slot="turn-skeleton"');

    const room: ChatRoom = { members: [], captain: { id: "c", name: "C" } };
    const inRoom = renderToStaticMarkup(
      <ChatRoomContext.Provider value={room}>
        <ConversationSkeleton />
      </ChatRoomContext.Provider>,
    );
    expect(inRoom).toContain('data-slot="chat-transcript-skeleton"');
    expect(renderToStaticMarkup(<ConversationSkeleton />)).toContain('data-slot="transcript-skeleton"');
  });
});
