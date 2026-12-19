import * as React from "react";
import { GitBranch } from "lucide-react";
import { useIntegrations, type IntegrationSummary } from "@ton618/core";
import { GitHubLogo, LarkLogo, SettingsCard } from "@ton618/ui";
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
const ENTRIES: readonly IntegrationEntry[] = [
  {
    id: "github",
    to: "/settings/integrations/github",
    title: "GitHub",
    description: "Repositories, pull requests, and your account",
    icon: <GitHubLogo />,
  },
  {
    id: "git_hosts",
    to: "/settings/integrations/git-hosts",
    title: "GitLab & Self-Hosted Git",
    description: "GitLab.com and self-hosted GitLab-compatible hosts via HTTPS token",
    icon: <GitBranch />,
  },
  {
    id: "lark",
    to: "/settings/integrations/lark",
    title: "Lark / Feishu",
    description: "Chat with your bots from Lark and reply in thread",
    icon: <LarkLogo />,
  },
];

/** Settings → Integrations: connected accounts and workspaces. */
export function IntegrationsPage(): React.JSX.Element {
  const query = useIntegrations();
  const byId = React.useMemo(() => {
    const map = new Map<string, IntegrationSummary>();
    for (const item of query.data ?? []) map.set(item.id, item);
    return map;
  }, [query.data]);

  return (
    <div className="flex flex-col gap-6">
      <SettingsPageHeader title="Integrations" description="Connected accounts and workspaces" />
      <SettingsCard>
        {ENTRIES.map((entry) =>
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
    </div>
  );
}
