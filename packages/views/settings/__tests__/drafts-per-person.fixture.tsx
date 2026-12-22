/**
 * The session gate around one message box, for the real-browser test of two people in one browser
 * (TON-394). HTTP is mocked by the test, which also decides who the server says this is, and when.
 */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { MemoryRouter } from "react-router-dom";
import { CoreProvider, queryKeys, useAuthMe, useComposerStore, useCore, useLogout, useWorkspaceStore } from "@ton618/core";
import { Button, Textarea } from "@ton618/ui";
import { AuthGate } from "../auth-gate";

const platform = {
  isDesktop: false, os: "web" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined,
};

/** Mounts anew the moment the person changes, as parts of the app do, and asks who this is. */
function Who(): React.JSX.Element {
  return <output>{useAuthMe().data?.userId}</output>;
}

function Message(): React.JSX.Element {
  const { queryClient } = useCore();
  const user = useWorkspaceStore((s) => s.lastUserId);
  Object.assign(window, { askWhoThisIs: () => queryClient.invalidateQueries({ queryKey: queryKeys.auth.me() }) });
  const draft = useComposerStore((s) => s.draftsByThread.t1 ?? "");
  const logout = useLogout();
  return (
    <main>
      <Who key={user} />
      <Textarea aria-label="Message" value={draft} onChange={(e) => useComposerStore.getState().setDraft("t1", e.target.value)} />
      <Button variant="ghost" onClick={() => logout.mutate()}>Log out</Button>
    </main>
  );
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} autoConnectWorkspaceEvents={false}>
    <MemoryRouter><AuthGate><Message /></AuthGate></MemoryRouter>
  </CoreProvider>,
);
