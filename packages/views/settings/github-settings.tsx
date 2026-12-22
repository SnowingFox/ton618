import * as React from "react";
import { useCompleteGitHubApp } from "@ton618/core";
import { buttonVariants, DotGridLoader, GitHubLogo, SettingsCard } from "@ton618/ui";
import { useLocation } from "react-router-dom";
import { AppLink } from "../navigation";
import { parseManifestCallback } from "./github-model";

// The GitHub settings live in Settings → Account → Integrations → GitHub
// (integrations/github-integration-page.tsx). This file keeps the self-host manifest callback.

/** /settings/github-app/callback: GitHub's manifest redirect. Completes the registration. */
export function GitHubAppCallback(): React.JSX.Element {
  const location = useLocation();
  const complete = useCompleteGitHubApp();
  const parsed = React.useMemo(() => parseManifestCallback(location.search), [location.search]);
  const started = React.useRef(false);
  const mutate = complete.mutate;

  React.useEffect(() => {
    if (started.current || "error" in parsed) return;
    started.current = true;
    mutate(parsed);
  }, [parsed, mutate]);

  const error = "error" in parsed ? parsed.error : complete.error?.message;
  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">GitHub App</h1>
      <SettingsCard>
        <div className="flex min-h-[88px] items-center gap-3 px-4 py-4">
          {error ? (
            <div className="flex flex-col gap-2">
              <span className="text-label font-medium text-destructive">Couldn't finish setting up the app</span>
              <span className="text-caption text-muted-foreground-2">{error}</span>
              <AppLink to="/settings/account/integrations/github" className="text-caption text-foreground underline">
                Back to GitHub settings
              </AppLink>
            </div>
          ) : complete.data ? (
            <>
              <GitHubLogo className="size-6 shrink-0 text-foreground" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="truncate text-label font-medium text-foreground">{complete.data.name} is ready</span>
                <span className="truncate text-micro text-muted-foreground-2">
                  Owned by {complete.data.owner}. Install it on the repositories agents should work on.
                </span>
              </div>
              <AppLink to="/settings/account/integrations/github" className={buttonVariants({ size: "sm", variant: "outline" })}>
                Continue
              </AppLink>
            </>
          ) : (
            <>
              <DotGridLoader size={16} label="Finishing" />
              <span className="text-caption text-muted-foreground-2 ton-shimmer">Finishing the GitHub App registration…</span>
            </>
          )}
        </div>
      </SettingsCard>
    </div>
  );
}
