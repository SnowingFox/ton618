import * as React from "react";
import { useGitHubIntegration, usePlatform, type CheckoutFix, type FixButton } from "@ton618/core";
import { Button, toast } from "@ton618/ui";
import { useOptionalNavigation } from "../navigation";
import { useOpenGitHub } from "../settings/integrations/use-open-github";
import { connectPage, fixLabel } from "../thread/setup-environment-model";
import { repoOwnerFromUrl } from "./new-project-model";

/** The one action that lets a person's account reach a repository. `returnTo` is where GitHub
 * sends them back to; a dialog keeps its page (`keepPage`) and closes before the app leaves it. */
export function GitFixButton({
  fix,
  button,
  address,
  returnTo,
  keepPage,
  onLeave,
}: {
  fix: CheckoutFix;
  button?: FixButton;
  address?: string;
  returnTo?: string;
  keepPage?: boolean;
  onLeave?: () => void;
}): React.JSX.Element {
  const github = useOpenGitHub();
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false, enabled: fix === "add_repo_access" });
  const platform = usePlatform();
  const nav = useOptionalNavigation();
  const run = () => {
    const page = connectPage(fix, button);
    if (page) {
      onLeave?.();
      nav?.push(page);
      return;
    }
    const owner = repoOwnerFromUrl(address ?? "").toLowerCase();
    const manageUrl = integration.data?.installations.find((i) => i.account.toLowerCase() === owner)?.manageUrl;
    if (fix === "add_repo_access" && manageUrl) {
      void platform.openExternal(manageUrl);
      toast.message("Add the repository on GitHub, then check again here.");
      return;
    }
    github.open({ intent: fix === "connect_github" ? "connect" : "install", ...(returnTo ? { returnTo } : {}) }, { keepPage });
  };
  return (
    <Button type="button" variant="outline" size="xs" disabled={github.pending} onClick={run}>
      {fixLabel(fix, button)}
    </Button>
  );
}
