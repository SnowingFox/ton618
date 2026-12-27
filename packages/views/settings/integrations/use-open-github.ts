import * as React from "react";
import {
  useConnectGitHubIntegration,
  usePlatform,
  type ConnectGitHubIntegrationInput,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { useOptionalNavigation } from "../../navigation";
import { newProjectPath } from "../../projects/new-project-model";

/** In the address of the GitHub page: its person was about to create a project, and GitHub leads back there. */
export const THEN_NEW_PROJECT = "then=new-project";

/** The GitHub page in a new tab, for a dialog that would be gone. The click itself opens the tab: a
 * browser blocks one that opens after the answer. The person may close the dialog or the tab
 * meanwhile, and a blocked tab leaves the page as it is, with a button that opens it. */
async function openBeside(ask: () => Promise<{ url: string }>): Promise<void> {
  const tab = window.open("about:blank", "_blank");
  if (tab) tab.opener = null;
  try {
    const { url } = await ask();
    if (tab?.closed) return;
    if (tab) tab.location.href = url;
    else {
      toast.message("Your browser blocked the new tab.", {
        duration: 30_000,
        action: { label: "Open GitHub", onClick: () => window.open(url, "_blank", "noopener") },
      });
    }
  } catch (e) {
    tab?.close();
    toast.error(e instanceof Error ? e.message : "GitHub couldn't be opened");
  }
}

/** Opens the GitHub page the server picked: this tab on the web, the system browser on desktop.
 * `keepPage` takes a new tab instead. */
export function useOpenGitHub() {
  const connect = useConnectGitHubIntegration();
  const platform = usePlatform();
  const nav = useOptionalNavigation();
  const back = nav?.searchParams.get("then") === "new-project" ? newProjectPath("github") : nav?.pathname;
  const { mutate, mutateAsync } = connect;
  const open = React.useCallback(
    (input: ConnectGitHubIntegrationInput = {}, opts?: { keepPage?: boolean }) => {
      const request = { returnTo: back, ...input };
      if (opts?.keepPage && !platform.isDesktop) {
        void openBeside(() => mutateAsync(request));
        return;
      }
      mutate(
        request,
        {
          onSuccess: ({ url }) => {
            if (platform.isDesktop) {
              void platform.openExternal(url);
              toast.message("Continue on GitHub in your browser, then come back here.");
            } else {
              window.location.assign(url);
            }
          },
          onError: (e) => toast.error(e.message),
        },
      );
    },
    [mutate, mutateAsync, platform, back],
  );
  return { open, pending: connect.isPending, intent: connect.variables?.intent };
}
