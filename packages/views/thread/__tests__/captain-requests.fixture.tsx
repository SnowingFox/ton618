/**
 * The "Needs you" button and its question tray beside a message box, for the real-browser test
 * (TON-387). HTTP is mocked by the test; `window.refresh` stands in for a live update.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, openPersonStorage, queryKeys } from "@ton618/core";
import { Textarea } from "@ton618/ui";
import { NavigationProvider } from "../../navigation";
import { CaptainRequestsPill, useCaptainRequests } from "../captain-requests-pill";
import { CaptainRequestsTray } from "../captain-requests-tray";

openPersonStorage("ana", "ana");
const queryClient = createDefaultQueryClient();
queryClient.setDefaultOptions({ queries: { retry: false, staleTime: 0 } });
const platform = {
  isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined,
};
const navigation = {
  pathname: "/captains/cap", searchParams: new URLSearchParams(), hash: "",
  push: () => undefined, replace: () => undefined, back: () => undefined, forward: () => undefined,
};

function Chat(): React.JSX.Element {
  const requests = useCaptainRequests("cap");
  const [open, setOpen] = React.useState(false);
  const [opened, setOpened] = React.useState("");
  return (
    <main>
      {requests && requests.length > 0 && !open && <CaptainRequestsPill count={requests.length} onOpen={() => setOpen(true)} />}
      <CaptainRequestsTray captainId="cap" requests={requests} open={open} covered={false} onClose={() => setOpen(false)} onOpenIssue={(issue) => setOpened(issue.code)} />
      <Textarea aria-label="Message" />
      <output>{opened}</output>
    </main>
  );
}

Object.assign(window, { refresh: () => queryClient.invalidateQueries({ queryKey: queryKeys.issues.all }) });
createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
    <NavigationProvider adapter={navigation}><Chat /></NavigationProvider>
  </CoreProvider>,
);
