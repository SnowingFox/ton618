import * as React from "react";
import { useGitHubIntegration, useRefreshGitHubIntegration, useSyncGitHubIntegration } from "@ton618/core";
import { GitHubLogo, SettingsCard, SettingsSection, Skeleton, toast } from "@ton618/ui";
import { useNavigation } from "../../navigation";
import { GitHubAccountSection } from "./github-account-section";
import { GitHubNotConfigured } from "./github-app-setup";
import { GitHubConnectionsSection } from "./github-connections-section";
import { RepositoriesSection } from "./github-repositories-section";
import { IntegrationIconTile } from "./integration-row";
import { parseGitHubReturn, stripGitHubReturn } from "./integrations-model";

/** Settings → Account → Integrations → GitHub: the person's own account and what it reaches. */
export function GitHubIntegrationPage(): React.JSX.Element {
  const query = useGitHubIntegration();
  const nav = useNavigation();
  const refreshAll = useRefreshGitHubIntegration();
  const sync = useSyncGitHubIntegration();
  const syncRef = React.useRef(sync.mutate);
  syncRef.current = sync.mutate;
  const handled = React.useRef("");

  // Back from github.com: toast once, re-read, and drop the params from the URL.
  const search = nav.searchParams.toString();
  React.useEffect(() => {
    const ret = parseGitHubReturn(search);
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
    nav.replace(`${nav.pathname}${stripGitHubReturn(`?${search}`)}`);
  }, [search, nav, refreshAll]);

  const data = query.data;
  return (
    <div className="flex flex-col gap-6">
      {/* The pane's top bar carries "Integrations" (TON-171). */}
      <div className="flex items-center gap-3">
        <IntegrationIconTile>
          <GitHubLogo />
        </IntegrationIconTile>
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <h2 className="text-title-sm font-medium tracking-[-0.01em] text-foreground">GitHub</h2>
          <p className="text-caption text-muted-foreground-2">Repositories, pull requests, and your account</p>
        </div>
      </div>

      {query.isLoading ? (
        <GitHubIntegrationSkeleton />
      ) : query.isError || !data ? (
        <SettingsCard>
          <div className="px-4 py-6 text-caption text-destructive">
            {query.error?.message ?? "Couldn't load your GitHub connection."}
          </div>
        </SettingsCard>
      ) : !data.appConfigured ? (
        <GitHubNotConfigured data={data} />
      ) : (
        <>
          <GitHubAccountSection data={data} />
          <GitHubConnectionsSection
            data={data}
            syncing={sync.isPending}
            onSync={() => sync.mutate(undefined, { onError: (e) => toast.error(e.message) })}
          />
          <RepositoriesSection data={data} />
        </>
      )}
    </div>
  );
}

function GitHubIntegrationSkeleton(): React.JSX.Element {
  return (
    <>
      <SettingsSection title="Your account" description="Clone, push, and open pull requests as you">
        <SettingsCard>
          <div className="flex min-h-16 items-center gap-3 px-4 py-3" aria-hidden="true">
            <Skeleton className="size-8 shrink-0 rounded-full" />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <Skeleton className="h-3.5 w-36 rounded-[3px]" />
              <Skeleton className="h-3 w-24 rounded-[3px]" />
            </div>
            <Skeleton className="h-6 w-[92px] rounded-full max-sm:hidden" />
            <Skeleton className="size-[var(--button-height-xs)] rounded-md" />
          </div>
        </SettingsCard>
      </SettingsSection>
      <SettingsSection title="Connections" description="Where the ton618 GitHub App is installed for you">
        <SettingsCard>
          <div className="h-8" aria-hidden="true" />
          <div className="flex min-h-14 items-center gap-3 px-4 py-2.5" aria-hidden="true">
            <Skeleton className="size-8 shrink-0 rounded-md" />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <Skeleton className="h-3.5 w-28 rounded-[3px]" />
              <Skeleton className="h-3 w-20 rounded-[3px]" />
            </div>
          </div>
        </SettingsCard>
      </SettingsSection>
    </>
  );
}
