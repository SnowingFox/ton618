import * as React from "react";
import {
  useConnectGitHubIntegration,
  usePlatform,
  type ConnectGitHubIntegrationInput,
} from "@ton618/core";
import { toast } from "@ton618/ui";
import { useOptionalNavigation } from "../../navigation";

/** Opens the GitHub page the server picked: this tab on the web, the system browser on desktop. */
export function useOpenGitHub() {
  const connect = useConnectGitHubIntegration();
  const platform = usePlatform();
  const pathname = useOptionalNavigation()?.pathname;
  const mutate = connect.mutate;
  const open = React.useCallback(
    (input: ConnectGitHubIntegrationInput = {}) =>
      mutate(
        { returnTo: pathname, ...input },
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
      ),
    [mutate, platform, pathname],
  );
  return { open, pending: connect.isPending, intent: connect.variables?.intent };
}
