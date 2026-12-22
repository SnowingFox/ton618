import * as React from "react";
import { useIntegrations, type IntegrationSummary } from "@ton618/core";
import { GitHubLogo, LarkLogo, SettingsCard } from "@ton618/ui";
import { GitBranch } from "lucide-react";
import { AppLink } from "../../navigation";
import { SettingsPageHeader } from "../settings-page-header";
import { IntegrationRow, IntegrationRowSkeleton } from "./integration-row";

interface IntegrationEntry {
  id: string;
  to: string;
  title: string;
  description: string;
  icon: React.ReactNode;
}

/** Fixed order (never by status). MCP servers live under Settings → Instructions & MCP. */
const ACCOUNT_ENTRIES: readonly IntegrationEntry[] = [
  {
    id: "github",
    to: "/settings/account/integrations/github",
    title: "GitHub",
    description: "Clone, push and open pull requests as you",
    icon: <GitHubLogo />,
  },
  {
    id: "git_hosts",
    to: "/settings/account/integrations/gitlab",
    title: "GitLab",
    description: "GitLab.com and self-hosted, with your own token",
    icon: <GitBranch />,
  },
];

const WORKSPACE_ENTRIES: readonly IntegrationEntry[] = [
  {
    id: "lark",
    to: "/settings/integrations/lark",
    title: "Lark / Feishu",
    description: "Chat with your bots from Lark and reply in thread",
    icon: <LarkLogo />,
  },
];

function IntegrationList({ entries }: { entries: readonly IntegrationEntry[] }): React.JSX.Element {
  const query = useIntegrations();
  const byId = React.useMemo(() => {
    const map = new Map<string, IntegrationSummary>();
    for (const item of query.data ?? []) map.set(item.id, item);
    return map;
  }, [query.data]);
  return (
    <>
      <SettingsCard>
        {entries.map((entry) =>
          query.isLoading ? (
            <IntegrationRowSkeleton key={entry.id} />
          ) : (
            <IntegrationRow
              key={entry.id}
              to={entry.to}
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
      <IntegrationList entries={ACCOUNT_ENTRIES} />
    </div>
  );
}

/** Settings → Workspace → Integrations: what the workspace shares. */
export function IntegrationsPage(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Integrations" description="Shared by the workspace" />
      <IntegrationList entries={WORKSPACE_ENTRIES} />
      <p className="px-0.5 text-caption text-muted-foreground-2">
        GitHub and GitLab are personal:{" "}
        <AppLink to="/settings/account/integrations" className="text-muted-foreground-1 underline underline-offset-[3px] hover:text-foreground">
          Account → Integrations
        </AppLink>
      </p>
    </div>
  );
}
