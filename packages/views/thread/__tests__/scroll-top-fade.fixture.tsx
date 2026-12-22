/** The real `TranscriptList` under the chat's top fade, wired like `ThreadPage` (TON-364). */
import * as React from "react";
import { createRoot } from "react-dom/client";
import {
  CoreProvider,
  createDefaultQueryClient,
  useLoadEarlierTurns,
  useThreadStreamStore,
  type ThreadDetail,
} from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { ScrollTopFade } from "../scroll-top-fade";
import { TranscriptList } from "../transcript-list";

const THREAD = "th-fade";
const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } });
const noop = () => undefined;
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: noop };
const navigation = { pathname: "/threads/th-fade", searchParams: new URLSearchParams(), hash: "", push: noop, replace: noop, back: noop, forward: noop };

let renders = 0;
function Chat(): React.JSX.Element {
  renders += 1;
  const stream = useThreadStreamStore((s) => s.threads[THREAD]);
  const { loadEarlier, loadingEarlier, hasMoreTurns, totalTurns } = useLoadEarlierTurns(THREAD);
  return (
    <div className="relative flex h-screen flex-col overflow-hidden">
      <ScrollTopFade
        data-slot="transcript-top-fade"
        scroller='[data-slot="transcript-scroll"]'
      />
      {stream && (
        <TranscriptList
          threadId={THREAD}
          stream={stream}
          hasMoreTurns={hasMoreTurns}
          loadingEarlier={loadingEarlier}
          totalTurns={totalTurns}
          onLoadEarlier={loadEarlier}
          onPinnedChange={noop}
        />
      )}
    </div>
  );
}

const api = {
  hydrate: (detail: Partial<ThreadDetail>) =>
    useThreadStreamStore.getState().hydrate(THREAD, {
      thread: { id: THREAD, title: "Fade", status: "idle" },
      latestSeq: 0,
      oldestTurnIndex: 0,
      liveActive: false,
      ...detail,
    } as unknown as ThreadDetail),
  renders: () => renders,
};
(window as unknown as { fade: typeof api }).fade = api;

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <TooltipProvider>
        <Chat />
      </TooltipProvider>
    </NavigationProvider>
  </CoreProvider>,
);
