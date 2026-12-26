import * as React from "react";
import { useIntegrations, type IntegrationSummary } from "@ton618/core";
import { SettingsCard } from "@ton618/ui";
import { AppLink } from "../../navigation";
import { SettingsPageHeader } from "../settings-page-header";
import type { SettingsScope } from "../settings-registry";
import { IntegrationRow, IntegrationRowSkeleton } from "./integration-row";
import { integrationNames, integrationPath, integrationsOf } from "./settings-integrations";

function IntegrationList({ scope }: { scope: SettingsScope }): React.JSX.Element {
  const query = useIntegrations();
  const byId = React.useMemo(() => {
    const map = new Map<string, IntegrationSummary>();
    for (const item of query.data ?? []) map.set(item.id, item);
    return map;
  }, [query.data]);
  return (
    <>
      <SettingsCard>
        {integrationsOf(scope).map((entry) =>
          query.isLoading ? (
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

/** Settings → Account → Integrations: the person's own accounts, in every workspace (TON-371). */
export function AccountIntegrationsPage(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Integrations" description="Your own accounts. Nobody else can use them." />
      <IntegrationList scope="account" />
    </div>
  );
}

/** Settings → Workspace → Integrations: what the workspace shares. */
export function IntegrationsPage(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Integrations" description="Shared by the workspace" />
      <IntegrationList scope="workspace" />
      <p className="px-0.5 text-caption text-muted-foreground-2">
        {`${integrationNames("account")} ${integrationsOf("account").length === 1 ? "is" : "are"} personal:`}{" "}
        <AppLink to="/settings/account/integrations" className="text-muted-foreground-1 underline underline-offset-[3px] hover:text-foreground">
          Account → Integrations
        </AppLink>
      </p>
    </div>
  );
}
