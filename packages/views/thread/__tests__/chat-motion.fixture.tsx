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
  buildThreadSnapshot,
  confirmLocalSteer,
  createDefaultQueryClient,
  registerLocalSteer,
  createIndexedDbSnapshotCache,
  queryKeys,
  resetLocalSends,
  useLoadEarlierTurns,
  useComposerStore,
  useThreadStreamStore,
  type ChatBlock,
  type ThreadDetail,
  type TurnRecord,
  type WaitsForOwner,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { ChatRoomContext, type ChatRoom } from "../../workstreams/chat-presentation";
import { ThreadReadOnlyContext } from "../thread-read-only";
import { TranscriptList } from "../transcript-list";
import { useThreadSend } from "../use-thread-send";
import { WaitsForOwnerLine } from "../waits-for-owner-line";
import { READ_WAITING_MESSAGE } from "../waits-for-owner-model";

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

let setMounted: (on: boolean) => void = () => undefined;
let setInChat: (on: boolean) => void = () => undefined;
let setReadOnly: (on: boolean) => void = () => undefined;
let setWaits: (items: WaitsForOwner[]) => void = () => undefined;
/** Leaving the chat entirely: the transcript and the send hook both unmount. */
let setHookMounted: (on: boolean) => void = () => undefined;

let sendViaHook: (text: string, attachments?: unknown[]) => void = () => undefined;
let readWaiting: () => void = () => undefined;
/** The viewer id the chat room knows (unset = the current-user lookup failed). */
let viewerKnown = true;

/** The page's real send hook (POST /turns, optimistic turn, steer conversion), HTTP mocked. */
function SendHook(): null {
  const stream = useThreadStreamStore((s) => s.threads[THREAD]);
  const send = useThreadSend({
    threadId: THREAD,
    detail: undefined,
    targets: [],
    activeTurnId: stream?.activeTurnId ?? null,
    chatRoomViewerId: viewerKnown ? "u-me" : undefined,
    questionRouting: { answerAsOther: false, submitText: () => false },
  });
  sendViaHook = (text, attachments) =>
    send.sendMessage(text, { fromComposer: false, attachments: attachments as never });
  readWaiting = () => send.sendMessage(READ_WAITING_MESSAGE, { fromComposer: false, fromButton: true, intent: "read_waiting" });
  return null;
}

function Transcript(): React.JSX.Element | null {
  const [mounted, setOn] = React.useState(true);
  const [hookMounted, setHookOn] = React.useState(true);
  const [inChat, setChat] = React.useState(true);
  setInChat = setChat;
  const [readOnly, setOnlyRead] = React.useState(false);
  setReadOnly = setOnlyRead;
  const [waits, setWaiting] = React.useState<WaitsForOwner[]>([]);
  setWaits = setWaiting;
  setMounted = (on) => {
    setOn(on);
    if (on) setHookOn(true);
  };
  setHookMounted = setHookOn;
  const stream = useThreadStreamStore((s) => s.threads[THREAD]);
  const history = useLoadEarlierTurns(THREAD);
  if (!hookMounted) return null;
  if (!mounted) return <SendHook />;
  return (
    <ChatRoomContext.Provider value={inChat ? room : null}>
      <div data-slot="conversation-column" data-look={inChat ? "chat" : "thread"} style={{ height: "100vh", display: "flex", flexDirection: "column" }}>
        <SendHook />
        <ThreadReadOnlyContext.Provider value={readOnly}><TranscriptList
          threadId={THREAD}
          stream={stream}
          activeTurnId={stream?.activeTurnId ?? null}
          hasMoreTurns={history.hasMoreTurns}
          loadingEarlier={history.loadingEarlier}
          totalTurns={history.totalTurns}
          onLoadEarlier={history.loadEarlier}
          afterLastTurn={waits.length > 0 ? <WaitsForOwnerLine items={waits} onRead={() => readWaiting()} /> : undefined}
        /></ThreadReadOnlyContext.Provider>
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
      /** A long thread: its latest turns, with older ones left on the server (GET …/history). */
      hydrateLatest: (turns: TurnRecord[], blocks: ChatBlock[], totalTurns: number) => void;
      addOptimistic: (turn: TurnRecord) => void;
      replaceOptimistic: (tempId: string, real: TurnRecord) => void;
      event: (event: Record<string, unknown>) => void;
      state: () => unknown;
      /** The disk snapshot the app would persist for the thread right now (JSON round trip). */
      snapshot: () => string | null;
      /** Restore a snapshot the way a cold load does (as if from IndexedDB). */
      restore: (json: string) => void;
      /** A different tab/page load: no in-memory sends, an empty store. */
      freshTab: () => void;
      mount: (on: boolean) => void;
      /** Draw the thread as a crew thread (the transcript look) instead of a chat. */
      asCrewThread: () => void;
      /** Somebody who may only read. */
      asReader: () => void;
      /** What another person set off in this captain, as its owner's page has it. */
      waits: (items: WaitsForOwner[]) => void;
      /** The person's unfinished message in the composer: written when text is given, then read. */
      draft: (text?: string) => string | undefined;
      /** Leave the chat: unmount the transcript and the send hook. */
      unmountAll: () => void;
      /** Another thread's sends in this tab (fills the send registry). */
      sendElsewhere: (count: number) => void;
      /** This tab queues a steer (the composer's steer path) and the server acknowledges it. */
      localSteer: (localId: string, text: string) => void;
      ackSteer: (localId: string, steerId: string) => void;
      /** Send through the real useThreadSend (POST /turns is answered by the test). */
      send: (text: string, attachments?: unknown[]) => void;
      /** Simulate a failed current-user lookup: sends carry no viewer id. */
      unknownViewer: () => void;
      /** Someone reacted to a turn's message (the server's list for that turn). */
      react: (turnId: string, emojis: string[], messageKey?: string) => void;
      /** Persist the thread through the real IndexedDB snapshot cache, then read it back. */
      persist: () => Promise<void>;
      loadPersisted: () => Promise<boolean>;
    };
  }
}

window.fixture = {
  hydrateLatest: (turns, blocks, totalTurns) =>
    store().hydrate(THREAD, { ...detail(turns, blocks), totalTurns, hasMoreTurns: true, oldestTurnIndex: turns[0]!.turnIndex } as ThreadDetail),
  hydrate: (turns, blocks, activeTurnId) => store().hydrate(THREAD, detail(turns, blocks, activeTurnId)),
  addOptimistic: (turn) => store().addOptimisticTurn(THREAD, turn),
  replaceOptimistic: (tempId, real) => store().replaceOptimisticTurn(THREAD, tempId, real),
  event: (event) => store().applyEvent(THREAD, ++seq + 10_000, new Date().toISOString(), event as never),
  state: () => store().threads[THREAD],
  snapshot: () => {
    const state = store().threads[THREAD];
    if (!state) return null;
    const snap = buildThreadSnapshot(state, detail(state.turnOrder.map((id) => state.turnsById[id]!), state.blockOrder.map((id) => state.blocksById[id]!)));
    return snap ? JSON.stringify(snap) : null;
  },
  restore: (json) => store().hydrate(THREAD, JSON.parse(json) as ThreadDetail, { fromSnapshot: true }),
  freshTab: () => {
    resetLocalSends();
    store().clearThread(THREAD);
  },
  mount: (on) => setMounted(on),
  asCrewThread: () => setInChat(false),
  asReader: () => setReadOnly(true),
  waits: (items) => setWaits(items),
  draft: (text) => {
    if (text !== undefined) useComposerStore.getState().setDraft(THREAD, text);
    return useComposerStore.getState().draftsByThread[THREAD];
  },
  unmountAll: () => setHookMounted(false),
  sendElsewhere: (count) => {
    for (let i = 0; i < count; i++) {
      const id = `optimistic-other-${i}`;
      store().addOptimisticTurn("other", { id, threadId: "other", userMessage: `m${i}`, harness: "claude-code", modelKey: "m", routeId: "r", status: "running", startedAt: new Date().toISOString() } as TurnRecord);
      store().replaceOptimisticTurn("other", id, { id: `real-other-${i}`, threadId: "other", userMessage: `m${i}`, harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: new Date().toISOString() } as TurnRecord);
    }
  },
  localSteer: (localId, text) => registerLocalSteer(THREAD, localId, text),
  ackSteer: (localId, steerId) => confirmLocalSteer(localId, steerId),
  send: (text, attachments) => sendViaHook(text, attachments),
  unknownViewer: () => {
    viewerKnown = false;
  },
  react: (turnId, emojis, messageKey = "assistant") =>
    queryClient.setQueryData(queryKeys.reactions.turn(THREAD, turnId), {
      reactions: emojis.map((emoji, i) => ({ id: `r-${turnId}-${i}`, turnId, messageKey, emoji, actorKind: "user", userId: "u-ana", createdAt: new Date().toISOString() })),
    }),
  persist: async () => {
    const json = window.fixture.snapshot();
    if (json) await createIndexedDbSnapshotCache()?.put("u-me:team", THREAD, JSON.parse(json) as ThreadDetail, 0);
  },
  loadPersisted: async () => {
    const hit = await createIndexedDbSnapshotCache()?.get("u-me:team", THREAD);
    if (!hit) return false;
    store().hydrate(THREAD, hit.detail, { fromSnapshot: true });
    return true;
  },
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
