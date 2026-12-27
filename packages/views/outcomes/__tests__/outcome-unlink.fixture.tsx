/** The outcome page's Threads and issues with their Unlink, for the real-browser test. HTTP is mocked by the test. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, useOutcome } from "@ton618/core";
import { Toaster } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { useOutcomeActionHandler } from "../outcome-actions";
import { OutcomeDetailView } from "../outcome-detail";

const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: 0 } });
const platform = {
  isDesktop: false,
  os: "macos" as const,
  apiBaseUrl: location.origin,
  wsBaseUrl: "wss://fixture.invalid",
  openExternal: () => undefined,
};
const navigation = {
  pathname: "/captains/outcomes/OC-1",
  searchParams: new URLSearchParams(),
  hash: "",
  push: () => undefined,
  replace: () => undefined,
  back: () => undefined,
  forward: () => undefined,
};

function Fixture(): React.JSX.Element | null {
  const detail = useOutcome("OC-1");
  const { onAction, onUnlink, pending, dialogs } = useOutcomeActionHandler(detail.data?.outcome);
  if (!detail.data) return null;
  return (
    <main className="mx-auto w-full max-w-3xl p-4">
      <OutcomeDetailView
        outcome={detail.data.outcome}
        readings={[]}
        events={[]}
        onAction={onAction}
        onUnlink={onUnlink}
        pendingAction={pending}
        range="30d"
        onRangeChange={() => undefined}
      />
      {dialogs}
      <Toaster />
    </main>
  );
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}>
      <Fixture />
    </NavigationProvider>
  </CoreProvider>,
);
