/**
 * Real SideThreadView in a real browser (TON-612): a linked captain tab uses the same chat
 * visibility as the full captain page (silent replies, crew bookkeeping, malformed leading
 * automation markers), while crew threads keep their transcript. Synthetic data only.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  queryKeys,
  useThreadStreamStore,
  type AuthMe,
  type ChatBlock,
  type MessageSource,
  type Thread,
  type ThreadDetail,
  type TurnRecord,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { SideThreadView } from "../side-thread-view";

const scenario = new URLSearchParams(location.search).get("scenario") ?? "history";
const platform = {
  isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined,
};
const navigation = {
  pathname: "/captains/page-1", searchParams: new URLSearchParams(), hash: "",
  push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined,
};
const at = "2026-12-28T10:00:00Z";
const ago = (mins: number) => new Date(Date.now() - mins * 60_000).toISOString();

const VIEWER: AuthMe = {
  kind: "user", workspaceId: "ws", activeWorkspaceId: "ws", userId: "u-me", name: "Me", role: "owner", signedIn: true,
};
const pageCaptain: Thread = {
  id: "page-1", code: "TH-74", title: "Atlas", isCaptain: true, workspaceId: "ws", targetId: "local",
  cwd: "/Users/lee/dev/acme", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high",
  status: "idle", createdByUserId: "u-me", lastActivityAt: at, createdAt: at, updatedAt: at,
} as Thread;

function captainThread(id: string, title = "ton618"): Thread {
  return {
    id, code: "TH-74", title, isCaptain: true, workspaceId: "ws", targetId: "local",
    cwd: "/Users/lee/dev/acme", harness: "claude-code", modelKey: "m", routeId: "r", effort: "high",
    status: "idle", permissionMode: "default", createdByUserId: "u-me",
    lastActivityAt: ago(1), createdAt: at, updatedAt: at,
  } as Thread;
}

const routine: MessageSource = {
  kind: "crew_update", report: "routine",
  items: [{ threadId: "c1", threadCode: "TH-2832", title: "Codex usage counts", status: "completed", summary: "Done." }],
};
const automation: MessageSource = { kind: "automation", automationId: "a-1", automationName: "FL-40 follow-up" };

let seq = 0;
const blk = (turnId: string, id: string, kind: "text" | "tool_call", patch: Record<string, unknown>): ChatBlock =>
  ({ id, turnId, seq: ++seq, createdAt: ago(20), ...patch, kind } as ChatBlock);

function historyDetail(thread: Thread): ThreadDetail {
  const turns: TurnRecord[] = [
    { id: "t-routine", threadId: thread.id, turnIndex: 1, userMessage: "[crew update]", source: routine,
      harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: ago(20), completedAt: ago(20), durationMs: 35_000 } as TurnRecord,
    { id: "t-auto", threadId: thread.id, turnIndex: 2, userMessage: "[automation wake-up]", source: automation,
      harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: ago(14), completedAt: ago(14), durationMs: 39_000 } as TurnRecord,
    { id: "t-answer", threadId: thread.id, turnIndex: 3, userMessage: "How is the release going?",
      senderUserId: "u-me", harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: ago(5), completedAt: ago(5), durationMs: 12_000 } as TurnRecord,
  ];
  const blocks: ChatBlock[] = [
    blk("t-routine", "b1", "tool_call", { callId: "c1", toolName: "Bash", category: "shell", status: "completed", input: { command: "bun test" }, startedAt: ago(20) }),
    blk("t-routine", "b2", "text", { content: "[no-reply]" }),
    blk("t-auto", "b3", "text", { content: "[no-reply]已将 FL-40 的 official 步骤更新为 todo 并设置提醒。" }),
    blk("t-answer", "b4", "text", { content: "Everything is shipped and verified." }),
  ];
  return { thread, turns, blocks, latestSeq: seq, totalTurns: 3, liveActive: false };
}

function liveDetail(thread: Thread, source: MessageSource = routine): ThreadDetail {
  const turns: TurnRecord[] = [
    { id: "t-live", threadId: thread.id, turnIndex: 1, userMessage: "[crew update]", source,
      harness: "claude-code", modelKey: "m", routeId: "r", status: "running", startedAt: ago(1) } as TurnRecord,
  ];
  const blocks: ChatBlock[] = [
    blk("t-live", "stream-block", "text", { content: "", streaming: true }),
  ];
  return { thread, turns, blocks, latestSeq: seq, totalTurns: 1, liveActive: true, activeTurnId: "t-live" };
}

function crewDetail(thread: Thread): ThreadDetail {
  const turns: TurnRecord[] = [
    { id: "t-crew", threadId: thread.id, turnIndex: 1, userMessage: "Run the tests",
      harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: ago(6), completedAt: ago(6) } as TurnRecord,
  ];
  const blocks: ChatBlock[] = [
    blk("t-crew", "c1", "text", { content: "All tests pass on this branch." }),
  ];
  return { thread, turns, blocks, latestSeq: seq, totalTurns: 1, liveActive: false };
}

const PARAGRAPH = "The build is green and the release is tagged, so the checks can start on the new version. ".repeat(6);

/** Enough answers to scroll; the last turn runs while `live`. */
function longDetail(thread: Thread, live: boolean): ThreadDetail {
  const turns = Array.from({ length: 6 }, (_, i) => ({
    id: `t-long-${i}`, threadId: thread.id, turnIndex: i + 1, userMessage: `Question ${i + 1}`,
    harness: "claude-code", modelKey: "m", routeId: "r", status: "completed", startedAt: ago(20 - i), completedAt: ago(20 - i),
  }) as TurnRecord);
  const blocks = turns.map((turn, i) => blk(turn.id, `long-${i}`, "text", { content: `${PARAGRAPH}\n\n${PARAGRAPH}` }));
  if (live) {
    turns.push({ ...turns[0], id: "t-live", turnIndex: 7, userMessage: "Go on", status: "running", startedAt: ago(1), completedAt: undefined } as TurnRecord);
    blocks.push(blk("t-live", "stream-block", "text", { content: "", streaming: true }));
  }
  return { thread, turns, blocks, latestSeq: seq, totalTurns: turns.length, liveActive: live, ...(live ? { activeTurnId: "t-live" } : {}) };
}

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } });
queryClient.setQueryData(queryKeys.auth.me(), VIEWER);

let threadId = "cap-pane";
let parent = pageCaptain;
let seedDetail = true;
let detail: ThreadDetail | undefined;

if (scenario === "history" || scenario === "warm" || scenario === "snapshot") {
  const t = captainThread(scenario === "history" ? "cap-pane" : scenario === "warm" ? "cap-warm" : "cap-snap");
  threadId = t.id;
  detail = historyDetail(t);
  if (scenario === "history") {
    queryClient.setQueryData(queryKeys.threads.detail(threadId), detail);
    useThreadStreamStore.getState().hydrate(threadId, detail);
  } else if (scenario === "warm") {
    useThreadStreamStore.getState().hydrate(threadId, detail);
  } else {
    useThreadStreamStore.getState().hydrate(threadId, detail, { fromSnapshot: true });
  }
} else if (scenario === "live") {
  const t = captainThread("cap-live");
  threadId = t.id;
  detail = liveDetail(t);
  queryClient.setQueryData(queryKeys.threads.detail(threadId), detail);
  useThreadStreamStore.getState().hydrate(threadId, detail);
} else if (scenario === "live-auto") {
  const t = captainThread("cap-live-auto");
  threadId = t.id;
  detail = liveDetail(t, automation);
  queryClient.setQueryData(queryKeys.threads.detail(threadId), detail);
  useThreadStreamStore.getState().hydrate(threadId, detail);
} else if (scenario === "crew") {
  const t = { ...captainThread("crew-1", "Fix tests"), isCaptain: false, captainId: "page-1", code: "TH-2832" } as Thread;
  threadId = t.id;
  detail = crewDetail(t);
  queryClient.setQueryData(queryKeys.threads.detail(threadId), detail);
  useThreadStreamStore.getState().hydrate(threadId, detail);
} else if (scenario.startsWith("long-")) {
  // long-crew, long-side, long-other: what the hint says; long-live: a crew thread that answers now
  const kind = scenario.slice(5);
  const owner = kind === "side" ? { parentThreadId: "page-1" } : kind === "other" ? {} : { captainId: "page-1" };
  const t = { ...captainThread(`th-${kind}`, "Slow query on the billing page"), isCaptain: false, code: "TH-2832", ...owner } as Thread;
  threadId = t.id;
  detail = longDetail(t, kind === "live");
  queryClient.setQueryData(queryKeys.threads.detail(threadId), detail);
  useThreadStreamStore.getState().hydrate(threadId, detail);
} else if (scenario === "detail") {
  const t = captainThread("cap-detail");
  threadId = t.id;
  detail = historyDetail(t);
  seedDetail = false;
}
void seedDetail;

declare global {
  interface Window {
    paneFixture: {
      emitText: (delta: string) => void;
      answerDetail: () => void;
      scenario: string;
      renders: () => number;
      openedParent: () => number;
    };
  }
}
let renders = 0;
let openedParent = 0;
window.paneFixture = {
  scenario,
  renders: () => renders,
  openedParent: () => openedParent,
  emitText: (delta: string) => {
    useThreadStreamStore.getState().applyEvent(
      threadId,
      ++seq,
      new Date().toISOString(),
      { type: "text_delta", turnId: "t-live", blockId: "stream-block", delta } as never,
    );
  },
  answerDetail: () => {
    if (detail) {
      queryClient.setQueryData(queryKeys.threads.detail(threadId), detail);
      useThreadStreamStore.getState().hydrate(threadId, detail);
    }
  },
};
void parent;

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <TooltipProvider>
        <div style={{ height: "100vh", display: "flex", flexDirection: "column" }}>
          <React.Profiler id="pane" onRender={() => { renders += 1; }}>
            <SideThreadView sideThreadId={threadId} parent={parent} onOpenParent={() => { openedParent += 1; }} />
          </React.Profiler>
        </div>
      </TooltipProvider>
    </NavigationProvider>
  </CoreProvider>,
);
