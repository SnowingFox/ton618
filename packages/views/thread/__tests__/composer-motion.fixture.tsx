/** The real composer card under a scrolling chat, for the size motion tests in a browser (TON-389). */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, useComposerStore, type TurnAttachment } from "@ton618/core";
import { TooltipProvider } from "@ton618/ui";
import { ComposerCard } from "../../composer/composer-card";
import { NavigationProvider } from "../../navigation";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: Infinity } });
const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };
const navigation = { pathname: "/captains/cap-1", searchParams: new URLSearchParams(), hash: "", push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined };
const noop = (): void => undefined;

function Page(): React.JSX.Element {
  const [items, setItems] = React.useState<TurnAttachment[]>([]);
  React.useEffect(() => {
    (window as unknown as { fixture: unknown }).fixture = { attach: setItems, clear: () => useComposerStore.getState().reset() };
  }, []);
  return (
    <div data-slot="conversation-column" style={{ height: "100vh", display: "flex", flexDirection: "column", justifyContent: "flex-end", padding: 12 }}>
      <ComposerCard
        threadId="cap-1" draftKey="cap-1" onSubmit={noop} harness="claude-code" onHarnessChange={noop} modelKey="claude-sonnet-5-5" routeId="official" onSelectModel={noop}
        effort="high" onEffortChange={noop} fastMode={false} onFastModeChange={noop} planMode={false} onPlanModeChange={noop}
        attachments={items} onAddAttachment={noop} onRemoveAttachment={(id: string) => setItems((prev) => prev.filter((item) => item.id !== id))}
      />
    </div>
  );
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <TooltipProvider>
        <Page />
      </TooltipProvider>
    </NavigationProvider>
  </CoreProvider>,
);
