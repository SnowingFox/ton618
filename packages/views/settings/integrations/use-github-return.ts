import * as React from "react";
import { useRefreshGitHubIntegration, useSyncGitHubIntegration } from "@ton618/core";
import { toast } from "@ton618/ui";
import { useNavigation } from "../../navigation";
import { parseGitHubReturn, stripGitHubReturn } from "./integrations-model";

/** Back from github.com: says once how it went, reads the connection again, and drops the params from the address. */
export function useGitHubReturn(enabled = true): void {
  const nav = useNavigation();
  const refreshAll = useRefreshGitHubIntegration();
  const sync = useSyncGitHubIntegration();
  const syncRef = React.useRef(sync.mutate);
  syncRef.current = sync.mutate;
  const handled = React.useRef("");
  const search = nav.searchParams.toString();
  React.useEffect(() => {
    const ret = enabled ? parseGitHubReturn(search) : null;
    if (!ret) handled.current = ""; // the same answer can come again later
    if (!ret || handled.current === search) return;
    handled.current = search;
    switch (ret.kind) {
      case "error":
        toast.error(ret.message);
        break;
      case "requested":
        toast.success("Installation requested. An owner of the organization has to approve it on GitHub.");
        break;
      case "installed":
        syncRef.current();
        toast.success("Back from GitHub. Refreshing…");
        break;
      default:
        toast.success(ret.installed ? "GitHub App installed" : "GitHub connected");
    }
    refreshAll();
    nav.replace(`${nav.pathname}${stripGitHubReturn(`?${search}`)}${nav.hash}`);
  }, [enabled, search, nav, refreshAll]);
}
