import type * as React from "react";
import { GitHubLogo, LarkLogo } from "@ton618/ui";
import { GitBranch } from "lucide-react";
import { extendableList, type ListEntry } from "../../common/extendable-list";
import { LarkIntegrationPage } from "../connectors/lark-integration-page";
import type { SettingsScope } from "../settings-registry";
import { GitHubIntegrationPage } from "./github-integration-page";
import { GitLabIntegrationPage } from "./gitlab-integration-page";

/** Everything Settings knows about one integration: its row, its page, how the search finds it and where it was before. */
export interface SettingsIntegration extends ListEntry {
  /** Its status in the row is the one that GET /api/integrations has under this id. */
  id: string;
  /** Whose it is, and so in which of the two lists: the person's own (Account), or shared by the workspace. */
  scope: SettingsScope;
  title: string;
  description: string;
  icon: React.ReactNode;
  /** The last part of its address (integrationPath). */
  slug: string;
  Page: React.ComponentType;
  /** Words with which the search finds it, besides its title. */
  keywords: readonly string[];
  /** Further things on its page that the search lists on their own. */
  options?: readonly { title: string; keywords: readonly string[] }[];
  /** Its older addresses. They lead to its page, like those of an entry that it replaces. */
  oldPaths?: readonly string[];
}

/**
 * The integrations in their fixed order (never by status). Another package adds one, or puts it in the place of another,
 * with `settingsIntegrations.add({ … })`. MCP servers live under Settings → Instructions & MCP.
 */
export const settingsIntegrations = extendableList<SettingsIntegration>([
  {
    id: "github",
    order: 10,
    scope: "account",
    title: "GitHub",
    description: "Clone, push and open pull requests as you",
    icon: <GitHubLogo />,
    slug: "github",
    Page: GitHubIntegrationPage,
    keywords: ["github", "repos", "repositories", "install", "app", "account", "pull request", "connect", "oauth", "reconnect", "disconnect"],
    // Personal since TON-371; older links and GitHub App setup URLs keep working.
    oldPaths: ["/settings/github", "/settings/github-app", "/settings/integrations/github"],
  },
  {
    id: "git_hosts",
    order: 20,
    scope: "account",
    title: "GitLab",
    description: "GitLab.com and self-hosted, with your own token",
    icon: <GitBranch />,
    slug: "gitlab",
    Page: GitLabIntegrationPage,
    keywords: ["gitlab", "self-hosted", "git hosts", "merge request", "mr", "pat", "personal access token", "oauth", "expiry"],
    oldPaths: ["/settings/integrations/git-hosts"],
  },
  {
    id: "lark",
    order: 10,
    scope: "workspace",
    title: "Lark / Feishu",
    description: "Chat with your bots from Lark and reply in thread",
    icon: <LarkLogo />,
    slug: "lark",
    Page: LarkIntegrationPage,
    keywords: ["lark", "feishu", "飞书", "chat", "bot", "qr", "scan", "create bot", "app id", "app secret", "access", "long connection", "connectors"],
    options: [{ title: "GitHub issue & PR triggers", keywords: ["issues", "pull request", "pr", "comments", "trigger", "@ton618", "connector"] }],
    oldPaths: ["/settings/connectors"],
  },
]);

export function integrationsOf(scope: SettingsScope): readonly SettingsIntegration[] {
  return settingsIntegrations.all().filter((entry) => entry.scope === scope);
}

export function integrationPath({ scope, slug }: Pick<SettingsIntegration, "scope" | "slug">): string {
  return `/settings/${scope === "account" ? "account/" : ""}integrations/${slug}`;
}

/** Where an older address (small letters, no slash at the end) leads now. */
export function integrationMovedTo(path: string): string | undefined {
  const is = (address: string) => address.toLowerCase() === path;
  const all = settingsIntegrations.all();
  if (all.some((entry) => is(integrationPath(entry)))) return undefined;
  const now = all.find((entry) =>
    [entry, ...settingsIntegrations.replacedBy(entry.id)].some((e) => is(integrationPath(e)) || e.oldPaths?.some(is)),
  );
  return now && integrationPath(now);
}

/** "GitHub and GitLab" */
export function integrationNames(scope: SettingsScope): string {
  return new Intl.ListFormat("en").format(integrationsOf(scope).map((entry) => entry.title));
}

/** What the search over all settings finds. */
export function integrationSearchRows(scope: SettingsScope): { title: string; path: string; keywords: readonly string[] }[] {
  return integrationsOf(scope).flatMap((entry) =>
    [entry, ...(entry.options ?? [])].map(({ title, keywords }) => ({ title, path: integrationPath(entry), keywords })),
  );
}
