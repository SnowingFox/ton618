import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, useThreadStreamStore, type CheckoutPlace, type PlatformAdapter, type QueuedMessage, type ThreadCheckoutStatus, type ThreadDetail, type TurnRecord } from "@ton618/core";
import { NavigationProvider } from "../../navigation";
import { setupEnvironmentView } from "../setup-environment-model";
import { TranscriptList } from "../transcript-list";

// A cloud thread whose turn waits for a machine or for credits, or whose message waits (TON-621). For scripts/machine-wait.test.mjs.

const THREAD = "th-1";
const PLATFORM = { isDesktop: false, os: "web", apiBaseUrl: "", wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined } as PlatformAdapter;
const SETUP = { id: THREAD, projectId: "p1", targetId: "cloud", title: "Update the readme" };
const noop = () => undefined;
const nav = { pathname: "/threads/th-1", searchParams: new URLSearchParams(), hash: "", push: noop, replace: noop, back: noop, forward: noop };

let show: (next: { place?: CheckoutPlace; queue?: QueuedMessage[] }) => void = noop;

function Page(): React.JSX.Element {
  const [state, setState] = React.useState<{ place?: CheckoutPlace; queue?: QueuedMessage[] }>({});
  show = setState;
  const stream = useThreadStreamStore((s) => s.threads[THREAD]);
  const at = "2026-12-29T10:00:00Z";
  const status = state.place
    ? ({ phase: "preparing", repo: "acme/web", startedAt: at, updatedAt: at, steps: [{ id: "sandbox_place_wait", label: "Waiting for a machine", status: "running" }], place: state.place } as ThreadCheckoutStatus)
    : undefined;
  return (
    <div data-slot="conversation-column" style={{ height: "100vh", display: "flex", flexDirection: "column" }}>
      <TranscriptList threadId={THREAD} stream={stream} activeTurnId={stream?.activeTurnId ?? null} isCloud setupView={setupEnvironmentView(status, { isCloud: true })} setupThread={SETUP} queue={state.queue} />
    </div>
  );
}

declare global {
  interface Window {
    machineWait: { open: (turns: TurnRecord[], activeTurnId?: string) => void; show: typeof show };
  }
}

window.machineWait = {
  open: (turns, activeTurnId) =>
    useThreadStreamStore.getState().hydrate(THREAD, {
      thread: { id: THREAD, title: "Update the readme", status: activeTurnId ? "running" : "idle" }, turns, blocks: [], latestSeq: 0, totalTurns: turns.length, hasMoreTurns: false,
      oldestTurnIndex: 0, liveActive: Boolean(activeTurnId), activeTurnId,
    } as unknown as ThreadDetail),
  show: (next) => show(next),
};

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={PLATFORM} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={nav}>
      <Page />
    </NavigationProvider>
  </CoreProvider>,
);
