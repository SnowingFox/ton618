import type * as React from "react";
import { useGitHubIntegration, useSyncGitHubIntegration } from "@ton618/core";
import { SettingsCard, SettingsSection, Skeleton, toast } from "@ton618/ui";
import { GitHubAccountSection } from "./github-account-section";
import { GitHubNotConfigured } from "./github-app-setup";
import { GitHubConnectionsSection } from "./github-connections-section";
import { RepositoriesSection } from "./github-repositories-section";
import { SettingsPage } from "../settings-page";
import { useGitHubReturn } from "./use-github-return";

/** Settings → Integrations → GitHub: the person's own account and what it reaches. */
export function GitHubIntegrationPage(): React.JSX.Element {
  const query = useGitHubIntegration();
  const sync = useSyncGitHubIntegration();
  useGitHubReturn();

  const data = query.data;
  return (
    <SettingsPage title="GitHub">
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
    </SettingsPage>
  );
}

function GitHubIntegrationSkeleton(): React.JSX.Element {
  return (
    <>
      <SettingsSection title="Your account">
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
      <SettingsSection title="Connections">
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
