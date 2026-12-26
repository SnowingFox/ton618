import * as React from "react";
import { useCodeProvider, useIntegrations, type IntegrationSummary } from "@ton618/core";
import { Button, SettingsCard, Skeleton } from "@ton618/ui";
import { SettingsPageHeader } from "../settings-page-header";
import type { SettingsScope } from "../settings-registry";
import { IntegrationRow, IntegrationRowSkeleton } from "./integration-row";
import { integrationPath, integrationsOf, useShownIntegrations } from "./settings-integrations";

/** The server didn't say which integrations it has. Reading it again is the only way on. */
function AskAgain({ onAsk }: { onAsk: () => void }): React.JSX.Element {
  return (
    <div className="px-4 py-3">
      <Button type="button" variant="outline" size="sm" onClick={onAsk}>Try again</Button>
    </div>
  );
}

function IntegrationList({ scope }: { scope: SettingsScope }): React.JSX.Element {
  const query = useIntegrations();
  const integrations = useShownIntegrations();
  const { failed, retry } = useCodeProvider();
  const byId = React.useMemo(() => {
    const map = new Map<string, IntegrationSummary>();
    for (const item of query.data ?? []) map.set(item.id, item);
    return map;
  }, [query.data]);
  if (integrationsOf(scope, integrations).length === 0) return <></>;
  if (failed && integrationsOf(scope, integrations).some((entry) => integrations.unsure(entry))) {
    return <SettingsCard><AskAgain onAsk={retry} /></SettingsCard>;
  }
  return (
    <>
      <SettingsCard>
        {integrationsOf(scope, integrations).map((entry) =>
          query.isLoading || integrations.unsure(entry) ? (
            <IntegrationRowSkeleton key={entry.id} />
          ) : (
            <IntegrationRow
              key={entry.id}
              to={integrationPath(entry)}
              icon={entry.icon}
              title={entry.title}
              description={entry.description}
              status={byId.get(entry.id)?.status ?? "not_connected"}
              detail={byId.get(entry.id)?.summary}
            />
          ),
        )}
      </SettingsCard>
      {query.isError && (
        <p className="text-caption text-destructive">
          {query.error?.message ?? "Couldn't load integration status."}
        </p>
      )}
    </>
  );
}

/** Where an integration's page is, as long as it isn't known whether it is shown. */
export function IntegrationPagePlaceholder(): React.JSX.Element {
  const { failed, retry } = useCodeProvider();
  if (failed) return <SettingsCard><AskAgain onAsk={retry} /></SettingsCard>;
  return (
    <div className="flex flex-col gap-6" aria-hidden="true" data-slot="integration-placeholder">
      <div className="flex items-center gap-3">
        <Skeleton className="size-10 shrink-0 rounded-[10px]" />
        <div className="flex min-w-0 flex-1 flex-col gap-1.5">
          <Skeleton className="h-4 w-24 rounded-[3px]" />
          <Skeleton className="h-3 w-64 max-w-full rounded-[3px]" />
        </div>
      </div>
      <SettingsCard>
        <IntegrationRowSkeleton />
      </SettingsCard>
    </div>
  );
}

/** Settings → Account → Integrations: the person's own accounts, in every workspace (TON-371). */
export function AccountIntegrationsPage(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Integrations" />
      <IntegrationList scope="account" />
    </div>
  );
}

/** Settings → Workspace → Integrations: what the workspace shares. */
export function IntegrationsPage(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Integrations" />
      <IntegrationList scope="workspace" />
    </div>
  );
}
