import * as React from "react";
import {
  ChevronDown,
  ChevronRight,
  ExternalLink,
  Lock,
  MoreHorizontal,
  RefreshCw,
  Search,
  Unlink,
} from "lucide-react";
import {
  useConnectGitHubIntegration,
  useCreateGitHubAppManifest,
  useDisconnectGitHubAccount,
  useGitHubIntegration,
  useGitHubIntegrationRepos,
  usePlatform,
  useRefreshGitHubIntegration,
  useSyncGitHubIntegration,
  useUnlinkGitHubInstallation,
  type ConnectGitHubIntegrationInput,
  type GitHubIntegration,
  type GitHubIntegrationInstallation,
  type GitHubIntegrationRepo,
} from "@ton618/core";
import {
  Button,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
  GitHubLogo,
  SettingsCard,
  SettingsSection,
  Skeleton,
  cn,
  toast,
} from "@ton618/ui";
import { AppLink, useNavigation } from "../../navigation";
import { defaultManifestBaseUrl, submitManifestForm } from "../github-model";
import { IntegrationIconTile, IntegrationStatusPill } from "./integration-row";
import {
  installationReach,
  parseGitHubReturn,
  sortIntegrationInstallations,
  stripGitHubReturn,
} from "./integrations-model";

const REPO_PAGE = 20;

/** Settings → Integrations → GitHub. */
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
        toast.success("Installation requested. An organization owner has to approve it on GitHub.");
        break;
      case "installed":
        // Installed from GitHub directly: link what the user's own token can see.
        syncRef.current();
        toast.success("Back from GitHub. Refreshing installations…");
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
      <div className="flex flex-col gap-1">
        <nav aria-label="Breadcrumb" className="flex items-center gap-1 text-caption text-muted-foreground-2">
          <AppLink to="/settings/integrations" className="transition-colors hover:text-foreground">
            Integrations
          </AppLink>
          <ChevronRight className="size-3.5 text-muted-foreground-3" />
          <span className="text-foreground">GitHub</span>
        </nav>
        <div className="flex items-center gap-3 pt-1">
          <IntegrationIconTile>
            <GitHubLogo />
          </IntegrationIconTile>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <h1 className="text-title font-semibold tracking-[-0.02em] text-foreground">GitHub</h1>
            <p className="text-caption text-muted-foreground-2">
              Repositories, pull requests, and your account. Agents get short-lived tokens for
              one repository at a time; nothing is stored on machines.
            </p>
          </div>
        </div>
      </div>

      {query.isLoading ? (
        <GitHubIntegrationSkeleton />
      ) : query.isError || !data ? (
        <SettingsCard>
          <div className="px-4 py-6 text-caption text-destructive">
            {query.error?.message ?? "Couldn't load the GitHub integration."}
          </div>
        </SettingsCard>
      ) : !data.appConfigured ? (
        <NotConfigured data={data} />
      ) : (
        <>
          <AccountSection data={data} />
          <WorkspaceAppSection data={data} syncing={sync.isPending} onSync={() => sync.mutate(undefined, {
            onSuccess: (res) => {
              if (res.needsUserAuth) toast.message("Connect your GitHub account to link new installations.");
            },
            onError: (e) => toast.error(e.message),
          })} />
          <RepositoriesSection data={data} />
        </>
      )}
    </div>
  );
}

/** Opens the GitHub page the server picked (system browser on desktop). */
function useOpenGitHub() {
  const connect = useConnectGitHubIntegration();
  const platform = usePlatform();
  const nav = useNavigation();
  const open = React.useCallback(
    (input: ConnectGitHubIntegrationInput = {}) =>
      connect.mutate(
        { returnTo: nav.pathname, ...input },
        {
          onSuccess: ({ url }) => {
            if (platform.isDesktop) {
              void platform.openExternal(url);
              toast.message("Continue on GitHub in your browser, then come back here.");
            } else {
              window.location.assign(url);
            }
          },
          onError: (e) => toast.error(e.message),
        },
      ),
    [connect, platform, nav.pathname],
  );
  return { open, pending: connect.isPending, intent: connect.variables?.intent };
}

function AccountSection({ data }: { data: GitHubIntegration }): React.JSX.Element {
  const { open, pending, intent } = useOpenGitHub();
  const disconnect = useDisconnectGitHubAccount();
  const account = data.account;
  const stale = account && !account.connected;
  return (
    <SettingsSection title="Your account">
      <SettingsCard>
        <div className="flex min-h-16 items-center gap-3 px-4 py-3">
          {account?.avatarUrl ? (
            <img src={account.avatarUrl} alt="" className="size-8 shrink-0 rounded-full border-[0.5px] border-border-1" />
          ) : (
            <span className="flex size-8 shrink-0 items-center justify-center rounded-full border-[0.5px] border-border-1 bg-section">
              <GitHubLogo className="size-4 text-muted-foreground-2" />
            </span>
          )}
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            {account ? (
              <>
                <span className="truncate text-label font-medium text-foreground">@{account.login}</span>
                <span className="truncate text-caption text-muted-foreground-2">
                  {stale
                    ? "Your GitHub authorization expired. Reconnect to keep pushing as you."
                    : `Connected as @${account.login} to clone, push, and open pull requests as you`}
                </span>
              </>
            ) : (
              <>
                <span className="truncate text-label font-medium text-foreground">Not connected</span>
                <span className="truncate text-caption text-muted-foreground-2">
                  Connect your GitHub account so pushes and pull requests are attributed to you
                </span>
              </>
            )}
          </div>
          {account && (
            <IntegrationStatusPill status={stale ? "needs_reconnect" : "connected"} className="max-sm:hidden" />
          )}
          {account && !stale ? (
            <Button
              size="xs"
              variant="ghost"
              disabled={disconnect.isPending}
              onClick={() =>
                disconnect.mutate(undefined, {
                  onSuccess: () => toast.success("GitHub account disconnected"),
                  onError: (e) => toast.error(e.message),
                })
              }
            >
              <span className={disconnect.isPending ? "ton-shimmer" : undefined}>Disconnect</span>
            </Button>
          ) : (
            <Button size="xs" variant="outline" disabled={pending} onClick={() => open({ intent: "connect" })}>
              {pending && intent === "connect" ? (
                <DotGridLoader size={12} label="Opening GitHub" />
              ) : (
                <GitHubLogo className="size-3.5" />
              )}
              <span>{account ? "Reconnect" : "Connect"}</span>
            </Button>
          )}
        </div>
      </SettingsCard>
    </SettingsSection>
  );
}

function WorkspaceAppSection({
  data,
  syncing,
  onSync,
}: {
  data: GitHubIntegration;
  syncing: boolean;
  onSync: () => void;
}): React.JSX.Element {
  const { open, pending, intent } = useOpenGitHub();
  const installations = sortIntegrationInstallations(data.installations);
  const installing = pending && intent === "install";
  return (
    <SettingsSection
      title="Workspace app"
      description="Accounts and repositories this workspace can reach through the TON 618 GitHub App."
      action={
        installations.length > 0 ? (
          <Button size="xs" variant="ghost" disabled={syncing} onClick={onSync}>
            <RefreshCw className="size-3.5" />
            <span className={syncing ? "ton-shimmer" : undefined}>Refresh</span>
          </Button>
        ) : undefined
      }
    >
      <SettingsCard>
        {installations.length === 0 ? (
          <div className="flex min-h-16 items-center gap-3 px-4 py-3">
            <IntegrationIconTile>
              <GitHubLogo />
            </IntegrationIconTile>
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="truncate text-label font-medium text-foreground">
                Install the {data.appName && data.appSource === "manifest" ? data.appName : "TON 618"} GitHub App
              </span>
              <span className="truncate text-caption text-muted-foreground-2">
                You choose which repositories TON 618 can reach
              </span>
            </div>
            <Button size="xs" variant="outline" disabled={installing} onClick={() => open({ intent: "install" })}>
              {installing ? <DotGridLoader size={12} label="Opening GitHub" /> : <ExternalLink className="size-3.5" />}
              <span>Install on GitHub</span>
            </Button>
          </div>
        ) : (
          <>
            {installations.map((inst) => (
              <InstallationRow key={inst.id} inst={inst} canManage={data.canManage} />
            ))}
            <div className="flex items-center gap-2 px-4 py-2">
              <Button size="xs" variant="ghost" disabled={installing} onClick={() => open({ intent: "install" })}>
                {installing ? <DotGridLoader size={12} label="Opening GitHub" /> : <ExternalLink className="size-3.5" />}
                <span>Install on another account</span>
              </Button>
              {syncing && (
                <span className="ml-auto text-micro text-muted-foreground-2 ton-shimmer">Checking GitHub…</span>
              )}
            </div>
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function InstallationRow({
  inst,
  canManage,
}: {
  inst: GitHubIntegrationInstallation;
  canManage: boolean;
}): React.JSX.Element {
  const platform = usePlatform();
  const unlink = useUnlinkGitHubInstallation();
  return (
    <div className="flex min-h-14 items-center gap-3 px-4 py-2.5">
      {inst.avatarUrl ? (
        <img
          src={inst.avatarUrl}
          alt=""
          className={cn(
            "size-8 shrink-0 border-[0.5px] border-border-1",
            inst.accountType === "Organization" ? "rounded-md" : "rounded-full",
            inst.suspended && "opacity-50 grayscale",
          )}
        />
      ) : (
        <span className="size-8 shrink-0 rounded-md bg-section" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="truncate text-label font-medium text-foreground">
          {inst.account}
          <span className="font-normal text-muted-foreground-2">
            {" "}
            · {inst.accountType === "Organization" ? "Organization" : "Personal account"}
          </span>
        </span>
        <span className="truncate text-caption text-muted-foreground-2">
          {inst.suspended ? "Suspended on GitHub. Agents can't use these repositories." : installationReach(inst)}
        </span>
      </div>
      {inst.suspended && (
        <span className="inline-flex h-6 shrink-0 items-center rounded-full border-[0.5px] border-border-2 bg-secondary px-2 text-micro font-medium text-foreground">
          Suspended
        </span>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger
          render={<Button type="button" variant="ghost" size="icon-xs" aria-label={`Actions for ${inst.account}`} />}
        >
          <MoreHorizontal className="size-3.5 text-muted-foreground-2" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          <DropdownMenuItem onClick={() => void platform.openExternal(inst.manageUrl)}>
            <ExternalLink className="size-3.5 text-muted-foreground-2" />
            <span>Manage access on GitHub</span>
          </DropdownMenuItem>
          {canManage && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant="destructive"
                disabled={unlink.isPending}
                onClick={() =>
                  unlink.mutate(inst.id, {
                    onSuccess: () => toast.success(`Unlinked ${inst.account} from this workspace`),
                    onError: (e) => toast.error(e.message),
                  })
                }
              >
                <Unlink className="size-3.5" />
                <span>Unlink</span>
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}

function RepositoriesSection({ data }: { data: GitHubIntegration }): React.JSX.Element | null {
  const [search, setSearch] = React.useState("");
  const [debounced, setDebounced] = React.useState("");
  const [shown, setShown] = React.useState(REPO_PAGE);
  React.useEffect(() => {
    const t = window.setTimeout(() => setDebounced(search.trim()), 200);
    return () => window.clearTimeout(t);
  }, [search]);
  React.useEffect(() => setShown(REPO_PAGE), [debounced]);
  const live = data.installations.some((i) => !i.suspended);
  const repos = useGitHubIntegrationRepos(debounced, undefined, { enabled: live });
  if (data.installations.length === 0) return null;

  const list = repos.data ?? [];
  const visible = list.slice(0, shown);
  return (
    <SettingsSection title="Repositories" description="What agents can clone, push to and open pull requests on.">
      <SettingsCard>
        <div className="flex h-10 items-center gap-2 px-3">
          <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search repositories"
            aria-label="Search repositories"
            className="h-full w-full bg-transparent text-caption text-foreground outline-none placeholder:text-muted-foreground-2 [&::-webkit-search-cancel-button]:hidden"
          />
          {repos.isFetching && !repos.isLoading && <DotGridLoader size={12} label="Searching" />}
        </div>
        {!live ? (
          <div className="px-4 py-6 text-center text-caption text-muted-foreground-2">
            Every installation is suspended.
          </div>
        ) : repos.isLoading ? (
          Array.from({ length: 4 }, (_, i) => <RepoRowSkeleton key={i} />)
        ) : repos.isError ? (
          <div className="px-4 py-6 text-center text-caption text-destructive">
            {repos.error?.message ?? "Couldn't list repositories."}
          </div>
        ) : visible.length === 0 ? (
          <div className="px-4 py-6 text-center text-caption text-muted-foreground-2">
            {debounced ? `No repositories match “${debounced}”.` : "No repositories yet. Add some on GitHub."}
          </div>
        ) : (
          <>
            {visible.map((repo) => (
              <RepoRow key={repo.fullName} repo={repo} />
            ))}
            {list.length > shown && (
              <div className="flex items-center justify-center px-4 py-1.5">
                <Button size="xs" variant="ghost" onClick={() => setShown((n) => n + REPO_PAGE)}>
                  <ChevronDown className="size-3.5" />
                  <span>
                    Show more <span className="tabular-nums text-muted-foreground-2">({list.length - shown})</span>
                  </span>
                </Button>
              </div>
            )}
          </>
        )}
      </SettingsCard>
    </SettingsSection>
  );
}

function RepoRow({ repo }: { repo: GitHubIntegrationRepo }): React.JSX.Element {
  const platform = usePlatform();
  const href = repo.htmlUrl || repo.url;
  return (
    <div className="flex h-11 items-center gap-2.5 px-4">
      <span className="min-w-0 flex-1 truncate text-caption">
        <span className="text-muted-foreground-2">{repo.owner}/</span>
        <span className="font-medium text-foreground">{repo.name}</span>
      </span>
      {repo.private && <Lock aria-label="Private" className="size-3 shrink-0 text-muted-foreground-3" />}
      {repo.defaultBranch && (
        <span className="max-w-24 shrink-0 truncate font-mono text-micro text-muted-foreground-3">
          {repo.defaultBranch}
        </span>
      )}
      {href && (
        <Button
          type="button"
          variant="ghost"
          size="icon-xs"
          aria-label={`Open ${repo.fullName} on GitHub`}
          onClick={() => void platform.openExternal(href)}
        >
          <ExternalLink className="size-3.5 text-muted-foreground-2" />
        </Button>
      )}
    </div>
  );
}

function RepoRowSkeleton(): React.JSX.Element {
  return (
    <div className="flex h-11 items-center gap-2.5 px-4" aria-hidden="true">
      <Skeleton className="h-3.5 w-48 rounded-[3px]" />
      <span className="flex-1" />
      <Skeleton className="h-3 w-10 rounded-[3px]" />
    </div>
  );
}

function NotConfigured({ data }: { data: GitHubIntegration }): React.JSX.Element {
  return (
    <>
      <SettingsCard>
        <div className="flex min-h-16 items-center gap-3 px-4 py-3">
          <IntegrationIconTile className="text-muted-foreground-2">
            <GitHubLogo />
          </IntegrationIconTile>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">GitHub App isn't configured on this server</span>
            <span className="text-caption text-muted-foreground-2">
              {data.canManage
                ? "Set TON618_GITHUB_APP_* on the server, or register an app for this server below."
                : "Ask a workspace owner or admin to set up the GitHub App."}
            </span>
          </div>
          <IntegrationStatusPill status="unavailable" className="max-sm:hidden" />
        </div>
        {data.configProblem && (
          <div className="px-4 py-2.5 text-caption text-destructive">{data.configProblem}</div>
        )}
      </SettingsCard>
      {data.canManage && <SelfHostAppDisclosure />}
    </>
  );
}

/** Owners/admins on a server without TON618_GITHUB_APP_*: register an app via the manifest flow. */
function SelfHostAppDisclosure(): React.JSX.Element {
  const create = useCreateGitHubAppManifest();
  const [open, setOpen] = React.useState(false);
  const [org, setOrg] = React.useState("");
  const start = () =>
    create.mutate(
      { org: org.trim() || undefined, baseUrl: defaultManifestBaseUrl(window.location.origin) },
      { onSuccess: (form) => submitManifestForm(form), onError: (e) => toast.error(e.message) },
    );
  return (
    <Collapsible open={open} onOpenChange={setOpen}>
      <SettingsCard>
        <CollapsibleTrigger
          render={
            <button
              type="button"
              className="flex h-11 w-full items-center gap-2 px-4 text-left text-caption font-medium text-muted-foreground-1 transition-colors hover:bg-secondary hover:text-foreground"
            />
          }
        >
          <ChevronRight className={cn("size-3.5 transition-transform", open && "rotate-90")} />
          Advanced (self-hosting)
        </CollapsibleTrigger>
        <CollapsibleContent>
          <div className="flex flex-col gap-3 px-4 py-3">
            <p className="text-caption text-muted-foreground-2">
              Register a GitHub App owned by you for this server. GitHub asks you to confirm, then
              returns here. Or run <code className="font-mono">ton github-app create</code>.
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <label className="flex items-center gap-2 text-micro text-muted-foreground-2">
                <span className="shrink-0">Organization (optional)</span>
                <input
                  value={org}
                  onChange={(e) => setOrg(e.target.value)}
                  placeholder="personal account"
                  className="h-6 w-44 rounded-md border-[0.5px] border-border-2 bg-field-bg px-2 text-caption text-foreground outline-none focus:border-ring"
                />
              </label>
              <Button size="xs" variant="outline" className="ml-auto" disabled={create.isPending} onClick={start}>
                {create.isPending ? <DotGridLoader size={12} label="Opening GitHub" /> : <GitHubLogo className="size-3.5" />}
                <span>Create GitHub App</span>
              </Button>
            </div>
          </div>
        </CollapsibleContent>
      </SettingsCard>
    </Collapsible>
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
              <Skeleton className="h-3.5 w-28 rounded-[3px]" />
              <Skeleton className="h-3 w-72 max-w-full rounded-[3px]" />
            </div>
            <Skeleton className="h-[var(--button-height-xs)] w-[84px] rounded-md" />
          </div>
        </SettingsCard>
      </SettingsSection>
      <SettingsSection
        title="Workspace app"
        description="Accounts and repositories this workspace can reach through the TON 618 GitHub App."
      >
        <SettingsCard>
          <div className="flex min-h-16 items-center gap-3 px-4 py-3" aria-hidden="true">
            <Skeleton className="size-10 shrink-0 rounded-[10px]" />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <Skeleton className="h-3.5 w-48 rounded-[3px]" />
              <Skeleton className="h-3 w-64 max-w-full rounded-[3px]" />
            </div>
            <Skeleton className="h-[var(--button-height-xs)] w-[128px] rounded-md" />
          </div>
        </SettingsCard>
      </SettingsSection>
    </>
  );
}
