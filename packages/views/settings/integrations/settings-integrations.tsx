import * as React from "react";
import { GitHubLogo, LarkLogo } from "@ton618/ui";
import { GitBranch } from "lucide-react";
import { extendableList, type ListEntry, type ListView } from "../../common/extendable-list";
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
  /**
   * A hook: whether it is shown. While it isn't, it has no row, page or address, the search doesn't find it, and the entry
   * that it replaces is back. undefined = not known yet: a placeholder stands for its row and its page. Left out, it is shown.
   */
  useShown?: () => boolean | undefined;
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

/** The integrations as this person sees them. */
export interface ShownIntegrations extends ListView<SettingsIntegration> {
  /** It isn't known yet whether this one is shown. */
  unsure(entry: SettingsIntegration): boolean;
}

export function integrationsWhere(shown: (entry: SettingsIntegration) => boolean | undefined): ShownIntegrations {
  return {
    ...settingsIntegrations.without((entry) => shown(entry) === false),
    unsure: (entry) => shown(entry) === undefined,
  };
}

const allShown = () => integrationsWhere(() => true);

export function useShownIntegrations(): ShownIntegrations {
  const [entries] = React.useState(settingsIntegrations.every); // kept: each brings a hook
  const answers = new Map<SettingsIntegration, boolean | undefined>();
  for (const entry of entries) answers.set(entry, entry.useShown ? entry.useShown() : true);
  return integrationsWhere((entry) => !answers.has(entry) || answers.get(entry));
}

export function integrationsOf(scope: SettingsScope, integrations = allShown()): readonly SettingsIntegration[] {
  return integrations.all().filter((entry) => entry.scope === scope);
}

export function integrationPath({ scope, slug }: Pick<SettingsIntegration, "scope" | "slug">): string {
  return `/settings/${scope === "account" ? "account/" : ""}integrations/${slug}`;
}

/** Every address of an entry: its own, its older ones, and those of what it replaces. */
export function integrationAddresses(entry: SettingsIntegration, integrations = allShown()): string[] {
  const all = [entry, ...integrations.replacedBy(entry.id)].flatMap((e) => [integrationPath(e), ...(e.oldPaths ?? [])]);
  return [...new Set(all.map((address) => address.toLowerCase()))];
}

/** The entry to which an address (small letters, no slash at the end) belongs. */
export function integrationAt(path: string, integrations = allShown()): SettingsIntegration | undefined {
  const all = integrations.all();
  return (
    all.find((entry) => integrationPath(entry).toLowerCase() === path) ??
    all.find((entry) => integrationAddresses(entry, integrations).includes(path))
  );
}

/** Where an older address (small letters, no slash at the end) leads now. Nowhere yet, while its entry may still be hidden. */
export function integrationMovedTo(path: string, integrations = allShown()): string | undefined {
  const entry = integrationAt(path, integrations);
  if (!entry || integrations.unsure(entry)) return undefined;
  const now = integrationPath(entry);
  return now.toLowerCase() === path ? undefined : now;
}

/** Without those of which it isn't known yet whether they are shown. */
export const knownIntegrations = (scope: SettingsScope, integrations: ShownIntegrations) =>
  integrationsOf(scope, integrations).filter((entry) => !integrations.unsure(entry));

/** "GitHub and GitLab" */
export function integrationNames(scope: SettingsScope, integrations = allShown()): string {
  return new Intl.ListFormat("en").format(knownIntegrations(scope, integrations).map((entry) => entry.title));
}

/** What the search over all settings finds. */
export function integrationSearchRows(scope: SettingsScope, integrations = allShown()): { title: string; path: string; keywords: readonly string[] }[] {
  return knownIntegrations(scope, integrations).flatMap((entry) =>
    [entry, ...(entry.options ?? [])].map(({ title, keywords }) => ({ title, path: integrationPath(entry), keywords })),
  );
}
