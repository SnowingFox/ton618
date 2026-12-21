/**
 * The captain chat transcript (real `TranscriptList`, `TurnView`, stream store) for the TON-335
 * motion tests in a real browser: sends, the optimistic → confirmed swap, history refetches, the
 * Working → reply handoff and streaming growth. HTTP is mocked by the test; the test drives the
 * store through `window.fixture`.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  useThreadStreamStore,
  type ChatBlock,
  type ThreadDetail,
  type TurnRecord,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { ChatRoomContext, type ChatRoom } from "../../workstreams/chat-presentation";
import { TranscriptList } from "../transcript-list";

const THREAD = "cap-1";
const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } });
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const navigation = {
  pathname: "/captains/cap-1",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};
const room: ChatRoom = {
  viewerId: "u-me",
  members: [
    { userId: "u-me", name: "Me" },
    { userId: "u-ana", name: "Ana" },
  ] as ChatRoom["members"],
  captain: { id: THREAD, name: "Atlas" },
};

function Transcript(): React.JSX.Element {
  const stream = useThreadStreamStore((s) => s.threads[THREAD]);
  return (
    <ChatRoomContext.Provider value={room}>
      <div data-slot="conversation-column" style={{ height: "100vh", display: "flex", flexDirection: "column" }}>
        <TranscriptList threadId={THREAD} stream={stream} activeTurnId={stream?.activeTurnId ?? null} />
        <div data-testid="after-marker" style={{ height: 1 }} />
      </div>
    </ChatRoomContext.Provider>
  );
}

const store = () => useThreadStreamStore.getState();
let seq = 0;
const detail = (turns: TurnRecord[], blocks: ChatBlock[], activeTurnId?: string): ThreadDetail =>
  ({
    thread: { id: THREAD, title: "Atlas", isCaptain: true, status: activeTurnId ? "running" : "idle" },
    turns,
    blocks,
    latestSeq: 0,
    totalTurns: turns.length,
    hasMoreTurns: false,
    oldestTurnIndex: 0,
    liveActive: Boolean(activeTurnId),
    activeTurnId,
  }) as unknown as ThreadDetail;

declare global {
  interface Window {
    fixture: {
      hydrate: (turns: TurnRecord[], blocks: ChatBlock[], activeTurnId?: string) => void;
      addOptimistic: (turn: TurnRecord) => void;
      replaceOptimistic: (tempId: string, real: TurnRecord) => void;
      event: (event: Record<string, unknown>) => void;
      state: () => unknown;
    };
  }
}

window.fixture = {
  hydrate: (turns, blocks, activeTurnId) => store().hydrate(THREAD, detail(turns, blocks, activeTurnId)),
  addOptimistic: (turn) => store().addOptimisticTurn(THREAD, turn),
  replaceOptimistic: (tempId, real) => store().replaceOptimisticTurn(THREAD, tempId, real),
  event: (event) => store().applyEvent(THREAD, ++seq + 10_000, new Date().toISOString(), event as never),
  state: () => store().threads[THREAD],
};

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <TooltipProvider>
        <Transcript />
      </TooltipProvider>
    </NavigationProvider>
  </CoreProvider>,
);
