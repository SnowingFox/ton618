import * as React from "react";
import {
  useConnectGitHubIntegration,
  usePlatform,
  type ConnectGitHubIntegrationInput,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { useOptionalNavigation } from "../../navigation";

/** Opens the GitHub page the server picked: this tab on the web, the system browser on desktop.
 * `keepPage` takes a new tab instead, for a dialog that would be gone. */
export function useOpenGitHub() {
  const connect = useConnectGitHubIntegration();
  const platform = usePlatform();
  const pathname = useOptionalNavigation()?.pathname;
  const mutate = connect.mutate;
  const open = React.useCallback(
    (input: ConnectGitHubIntegrationInput = {}, opts?: { keepPage?: boolean }) => {
      // Opened by the click itself: a browser blocks a tab that opens after the answer.
      const tab = opts?.keepPage && !platform.isDesktop ? window.open("about:blank", "_blank") : null;
      mutate(
        { returnTo: pathname, ...input },
        {
          onSuccess: ({ url }) => {
            if (platform.isDesktop) {
              void platform.openExternal(url);
              toast.message("Continue on GitHub in your browser, then come back here.");
            } else if (tab) {
              tab.location.href = url;
            } else {
              window.location.assign(url);
            }
          },
          onError: (e) => {
            tab?.close();
            toast.error(e.message);
          },
        },
      );
    },
    [mutate, platform, pathname],
  );
  return { open, pending: connect.isPending, intent: connect.variables?.intent };
}
