/** A button that deletes a thread, with the dialogs of the app shell. The test answers its requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient, resetClientStateForAuthChange, resetClientStateForWorkspaceSwitch } from "@ton618/core";
import { forgetThread } from "../../../core/queries/thread-access-loss";
import { Button, Toaster } from "@ton618/ui";
import { DeleteSandboxDialogHost, useDeleteAskingAboutSandbox } from "../../thread/delete-with-sandbox";
import { SharedWorkDialogHost } from "../shared-work-dialog";

const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };

function Page(): React.JSX.Element {
  const thread = useDeleteAskingAboutSandbox("thread");
  const [deleted, setDeleted] = React.useState(false);
  return <Button variant="outline" size="sm" className="m-4" onClick={() => thread.remove("t1", () => setDeleted(true))}>{deleted ? "It is deleted" : "Delete the thread"}</Button>;
}

const queryClient = createDefaultQueryClient();
const root = createRoot(document.getElementById("root")!);
const show = () =>
  root.render(
    <CoreProvider platform={platform} queryClient={queryClient} autoConnectWorkspaceEvents={false}>
      <Page />
      <DeleteSandboxDialogHost />
      <SharedWorkDialogHost />
      <Toaster />
    </CoreProvider>,
  );
const signIn = (userId: string) => {
  resetClientStateForAuthChange({ queryClient, nextSession: { userId, workspaceId: `of-${userId}` } });
  show();
};
Object.assign(window, {
  signOut: () => {
    resetClientStateForAuthChange({ queryClient });
    root.render(<p>Signed out</p>);
  },
  signIn,
  switchWorkspace: () => resetClientStateForWorkspaceSwitch({ queryClient, nextWorkspaceId: "another" }),
  loseThread: (id: string) => forgetThread(queryClient, id),
});
signIn("ada");
