/** A button that deletes a thread, with the dialogs of the app shell. The test answers its requests. */
import * as React from "react";
import { createRoot } from "react-dom/client";
import { CoreProvider, createDefaultQueryClient } from "@ton618/core";
import { Button, Toaster } from "@ton618/ui";
import { DeleteSandboxDialogHost, useDeleteAskingAboutSandbox } from "../../thread/delete-with-sandbox";
import { SharedWorkDialogHost } from "../shared-work-dialog";

const platform = { isDesktop: false, os: "macos" as const, apiBaseUrl: location.origin, wsBaseUrl: "wss://fixture.invalid", openExternal: () => undefined };

function Page(): React.JSX.Element {
  const thread = useDeleteAskingAboutSandbox("thread");
  const [deleted, setDeleted] = React.useState(false);
  return <Button variant="outline" size="sm" className="m-4" onClick={() => thread.remove("t1", () => setDeleted(true))}>{deleted ? "It is deleted" : "Delete the thread"}</Button>;
}

createRoot(document.getElementById("root")!).render(
  <CoreProvider platform={platform} queryClient={createDefaultQueryClient()} autoConnectWorkspaceEvents={false}>
    <Page />
    <DeleteSandboxDialogHost />
    <SharedWorkDialogHost />
    <Toaster />
  </CoreProvider>,
);
