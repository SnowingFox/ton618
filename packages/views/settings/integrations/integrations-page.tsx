import * as React from "react";
import { useIntegrations, type IntegrationSummary } from "@ton618/core";
import { SettingsCard, Skeleton } from "@ton618/ui";
import { SettingsLinkRow } from "../settings-link-row";
import { SettingsPage } from "../settings-page";
import type { SettingsScope } from "../settings-registry";
import { settingsRole, useSettingsWorkspace } from "../settings-workspace";
import { IntegrationRow, IntegrationRowSkeleton } from "./integration-row";
import { integrationPath, integrationsOf, useShownIntegrations } from "./settings-integrations";

function IntegrationList({ scope }: { scope: SettingsScope }): React.JSX.Element {
  const query = useIntegrations();
  const integrations = useShownIntegrations();
  const byId = React.useMemo(() => {
    const map = new Map<string, IntegrationSummary>();
    for (const item of query.data ?? []) map.set(item.id, item);
    return map;
  }, [query.data]);
  if (integrationsOf(scope, integrations).length === 0) return <></>;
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

/** Settings → Integrations: the person's own accounts, in every workspace (TON-371). */
export function AccountIntegrationsPage(): React.JSX.Element {
  return (
    <SettingsPage title="Integrations">
      <IntegrationList scope="account" />
    </SettingsPage>
  );
}

/** Settings → Organization → Integrations: what the organization shares. */
export function IntegrationsPage(): React.JSX.Element {
  return (
    <SettingsPage title="Integrations">
      <IntegrationList scope="workspace" />
      {settingsRole(useSettingsWorkspace()).canAdmin && (
        <SettingsCard><SettingsLinkRow to="/settings/integrations/permissions" title="Permissions" description="Who may use which account" /></SettingsCard>
      )}
    </SettingsPage>
  );
}
