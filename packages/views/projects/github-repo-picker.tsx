import * as React from "react";
import { Check, ExternalLink, Lock, RefreshCw, Search } from "lucide-react";
import {
  useConnectGitHubIntegration,
  useGitHubIntegration,
  useGitHubIntegrationRepos,
  usePlatform,
  useRefreshGitHubIntegration,
  useSyncGitHubIntegration,
  type GitHubIntegration,
  type GitHubIntegrationRepo,
  type GitHubRepo,
} from "@ton618/core";
import {
  Input, Button, GitHubLogo, Skeleton, cn, toast } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { useNavigation } from "../navigation";
import { useListCursor } from "./combobox";

/** Same footprint in every state (search 36 + list 208 + footer 32 + borders), no layout shift. */
const PICKER_HEIGHT = "h-[279px]";

/** Parse `owner/repo`, an https clone URL, or an ssh clone URL into a repo stub. */
export function parseRepoInput(raw: string): GitHubRepo | null {
  const text = raw.trim();
  if (!text) return null;
  const patterns = [
    /^https?:\/\/github\.com\/([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/i,
    /^git@github\.com:([\w.-]+)\/([\w.-]+?)(?:\.git)?$/i,
    /^([\w.-]+)\/([\w.-]+)$/,
  ];
  for (const re of patterns) {
    const m = re.exec(text);
    if (m) {
      const owner = m[1]!;
      const name = m[2]!.replace(/\.git$/i, "");
      return {
        name,
        owner,
        fullName: `${owner}/${name}`,
        private: false,
        cloneUrl: `https://github.com/${owner}/${name}.git`,
        htmlUrl: `https://github.com/${owner}/${name}`,
      };
    }
  }
  return null;
}

/** What the GitHub tab can do right now (pure; see GitHubRepoPicker). */
export type GitHubPickerState =
  | { kind: "loading" }
  | { kind: "unavailable"; problem?: string }
  | { kind: "connect"; reconnect: boolean }
  | { kind: "install"; login?: string }
  | { kind: "ready" };

export function gitHubPickerState(
  data: GitHubIntegration | undefined,
  loading: boolean,
): GitHubPickerState {
  if (loading && !data) return { kind: "loading" };
  if (!data || !data.appConfigured) return { kind: "unavailable", problem: data?.configProblem };
  const live = data.installations.filter((i) => !i.suspended);
  if (live.length > 0) return { kind: "ready" };
  if (!data.account || !data.account.connected) {
    return { kind: "connect", reconnect: Boolean(data.account && !data.account.connected) };
  }
  return { kind: "install", login: data.account.login };
}

/** Owner groups in a stable order: the signed-in account first, then alphabetical. */
export function groupReposByOwner<T extends { owner: string }>(
  repos: readonly T[],
  firstOwner?: string,
): { owner: string; repos: T[] }[] {
  const map = new Map<string, T[]>();
  for (const r of repos) {
    const list = map.get(r.owner);
    if (list) list.push(r);
    else map.set(r.owner, [r]);
  }
  const first = firstOwner?.toLowerCase();
  return [...map.entries()]
    .sort(([a], [b]) => {
      if (first) {
        if (a.toLowerCase() === first) return -1;
        if (b.toLowerCase() === first) return 1;
      }
      return a.toLowerCase().localeCompare(b.toLowerCase());
    })
    .map(([owner, list]) => ({ owner, repos: list }));
}

function toGitHubRepo(r: GitHubIntegrationRepo): GitHubRepo {
  return {
    name: r.name,
    owner: r.owner,
    fullName: r.fullName,
    description: r.description,
    defaultBranch: r.defaultBranch,
    private: r.private ?? r.isPrivate,
    cloneUrl: r.cloneUrl || `https://github.com/${r.fullName}.git`,
    htmlUrl: r.htmlUrl || r.url,
    sshUrl: r.sshUrl,
    updatedAt: r.updatedAt,
  };
}

/** Opens a GitHub page the server picked (system browser on desktop, same tab on web). */
function useOpenGitHub(returnTo: string) {
  const connect = useConnectGitHubIntegration();
  const platform = usePlatform();
  return {
    pending: connect.isPending,
    open: (intent?: "connect" | "install") =>
      connect.mutate(
        { returnTo, intent },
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
  };
}

/** Re-sync installations whenever the window regains focus after a trip to github.com. */
function useResyncOnReturn(active: boolean) {
  const sync = useSyncGitHubIntegration();
  const refresh = useRefreshGitHubIntegration();
  const away = React.useRef(false);
  React.useEffect(() => {
    if (!active) return;
    const onVis = () => {
      if (document.visibilityState === "hidden") {
        away.current = true;
      } else if (away.current) {
        away.current = false;
        sync.mutate(undefined, { onSettled: () => refresh() });
      }
    };
    document.addEventListener("visibilitychange", onVis);
    window.addEventListener("focus", onVis);
    return () => {
      document.removeEventListener("visibilitychange", onVis);
      window.removeEventListener("focus", onVis);
    };
  }, [active, sync, refresh]);
  return sync;
}

export interface GitHubRepoPickerProps {
  selected: GitHubRepo | null;
  onSelect: (repo: GitHubRepo) => void;
  className?: string;
}

/**
 * Repositories the workspace's ton618 GitHub App installations reach (installation tokens on
 * the server; no gh CLI, no device). Not connected: one "Connect GitHub" button. A repository
 * missing: "Add repositories on GitHub" opens the installation settings and re-syncs on return.
 */
export function GitHubRepoPicker({
  selected,
  onSelect,
  className,
}: GitHubRepoPickerProps): React.JSX.Element {
  const nav = useNavigation();
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const state = gitHubPickerState(integration.data, integration.isLoading);
  const ready = state.kind === "ready";
  const reposQuery = useGitHubIntegrationRepos("", undefined, { enabled: ready });
  const sync = useResyncOnReturn(state.kind !== "loading" && state.kind !== "unavailable");
  const github = useOpenGitHub(`${nav.pathname}${nav.searchParams.toString() ? `?${nav.searchParams}` : ""}`);

  const [search, setSearch] = React.useState("");
  const listRef = React.useRef<HTMLDivElement>(null);

  const repos = React.useMemo(() => (reposQuery.data ?? []).map(toGitHubRepo), [reposQuery.data]);
  const filtered = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return repos;
    return repos.filter(
      (r) => r.fullName.toLowerCase().includes(q) || (r.description ?? "").toLowerCase().includes(q),
    );
  }, [repos, search]);
  const typedRepo = React.useMemo(() => {
    const parsed = parseRepoInput(search);
    if (!parsed) return null;
    return repos.some((r) => r.fullName.toLowerCase() === parsed.fullName.toLowerCase()) ? null : parsed;
  }, [repos, search]);

  const login = integration.data?.account?.login;
  const groups = React.useMemo(() => groupReposByOwner(filtered, login), [filtered, login]);
  // Flat order for the keyboard cursor: the pasted repo, then groups in display order.
  const items = React.useMemo(
    () => [...(typedRepo ? [typedRepo] : []), ...groups.flatMap((g) => g.repos)],
    [groups, typedRepo],
  );
  const { active, setActive, move } = useListCursor(items.length, search);
  React.useEffect(() => {
    listRef.current?.querySelector<HTMLElement>(`[data-index="${active}"]`)?.scrollIntoView({ block: "nearest" });
  }, [active]);

  const manageUrl = integration.data?.installations.find((i) => !i.suspended)?.manageUrl;
  const addRepos = () => {
    if (manageUrl) {
      window.open(manageUrl, "_blank", "noopener,noreferrer");
      toast.message("Add the repository on GitHub, then come back: the list refreshes.");
    } else {
      github.open("install");
    }
  };

  if (state.kind === "loading") {
    return (
      <div className={cn("flex flex-col gap-2 rounded-lg border border-border-1 bg-card p-3", PICKER_HEIGHT, className)}>
        <Skeleton className="h-4 w-40" />
        <Skeleton className="h-4 w-64" />
        <Skeleton className="h-4 w-52" />
      </div>
    );
  }

  if (state.kind !== "ready") {
    return (
      <GitHubConnectNotice
        state={state}
        pending={github.pending || sync.isPending}
        onConnect={() => github.open(state.kind === "connect" && state.reconnect ? "connect" : "install")}
        onRefresh={() => sync.mutate(undefined, { onError: (e) => toast.error(e.message) })}
        className={className}
      />
    );
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      move(1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      move(-1);
    } else if (e.key === "Enter") {
      e.preventDefault();
      const repo = items[active];
      if (repo) onSelect(repo);
    }
  };

  let index = typedRepo ? 1 : 0;
  return (
    <div
      data-slot="github-repo-picker"
      className={cn("flex min-w-0 flex-col overflow-hidden rounded-lg border border-border-1 bg-card", PICKER_HEIGHT, className)}
    >
      <div className="flex shrink-0 items-center gap-2 border-b border-border-1 px-2.5">
        <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
        <Input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={handleKeyDown}
          placeholder="Search repositories"
          aria-label="Search repositories"
          autoComplete="off"
          spellCheck={false}
          className="h-9 min-w-0 flex-1 bg-transparent text-label text-foreground outline-none placeholder:text-muted-foreground-2 max-sm:text-[16px]"
        />
        <span className="inline-flex shrink-0 items-center gap-1 text-micro text-muted-foreground-2">
          <GitHubLogo size={11} />
          {login ?? integration.data?.installations[0]?.account}
        </span>
      </div>

      <div ref={listRef} role="listbox" aria-label="Repositories" className="no-scrollbar min-h-0 flex-1 overflow-y-auto p-1">
        {reposQuery.isLoading ? (
          <div className="flex flex-col gap-1 p-1">
            {Array.from({ length: 5 }, (_, i) => (
              <div key={i} className="flex items-center gap-2.5 px-1.5 py-1.5">
                <Skeleton className="size-5 rounded-full" />
                <Skeleton className="h-3.5 w-48" />
              </div>
            ))}
          </div>
        ) : reposQuery.isError ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center text-caption text-muted-foreground-2">
            <span>GitHub didn’t list the repositories: {reposQuery.error.message}</span>
            <Button type="button" size="xs" variant="outline" onClick={() => void reposQuery.refetch()}>
              <RefreshCw className="size-3" />
              <span>Try again</span>
            </Button>
          </div>
        ) : items.length === 0 ? (
          <div className="flex h-full flex-col items-center justify-center gap-2 px-6 text-center text-caption text-muted-foreground-2">
            <span>{search.trim() ? "No repository matches." : "The app can’t see any repository yet."}</span>
            <Button variant="outline" type="button" size="xs" onClick={addRepos}>
              <ExternalLink className="size-3" />
              <span>Add repositories on GitHub</span>
            </Button>
          </div>
        ) : (
          <>
            {typedRepo && (
              <RepoRow
                repo={typedRepo}
                index={0}
                typed
                active={active === 0}
                selected={selected?.fullName === typedRepo.fullName}
                onHover={setActive}
                onSelect={onSelect}
              />
            )}
            {groups.map((g) => (
              <div key={g.owner} role="group" aria-label={g.owner}>
                <div className="px-2 pt-2 pb-1 text-micro font-medium text-muted-foreground-3">{g.owner}</div>
                {g.repos.map((repo) => {
                  const i = index++;
                  return (
                    <RepoRow
                      key={repo.fullName}
                      repo={repo}
                      index={i}
                      active={active === i}
                      selected={selected?.fullName === repo.fullName}
                      onHover={setActive}
                      onSelect={onSelect}
                    />
                  );
                })}
              </div>
            ))}
          </>
        )}
      </div>

      <div className="flex h-8 shrink-0 items-center justify-between gap-2 border-t border-border-1 px-2.5 text-micro text-muted-foreground-2">
        <span className="truncate">Repository missing?</span>
        <Button variant="ghost"
          type="button"
          onClick={addRepos}
          className="inline-flex shrink-0 cursor-pointer items-center gap-1 font-medium text-foreground hover:underline"
        >
          Add repositories on GitHub
          <ExternalLink className="size-3" />
        </Button>
      </div>
    </div>
  );
}

function RepoRow({
  repo,
  index,
  typed = false,
  active,
  selected,
  onHover,
  onSelect,
}: {
  repo: GitHubRepo;
  index: number;
  typed?: boolean;
  active: boolean;
  selected: boolean;
  onHover: (i: number) => void;
  onSelect: (repo: GitHubRepo) => void;
}): React.JSX.Element {
  return (
    <div
      role="option"
      aria-selected={selected}
      data-index={index}
      onMouseMove={() => {
        if (!active) onHover(index);
      }}
      onClick={() => onSelect(repo)}
      className={cn(
        "flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 select-none",
        active && "bg-popover-hover",
      )}
    >
      <img
        src={`https://github.com/${encodeURIComponent(repo.owner)}.png?size=40`}
        alt=""
        width={20}
        height={20}
        loading="lazy"
        className="size-5 shrink-0 rounded-full bg-secondary"
      />
      <div className="flex min-w-0 flex-1 flex-col">
        <div className="flex min-w-0 items-center gap-1.5">
          <span className="truncate text-label text-foreground">
            {typed && <span className="text-muted-foreground-2">Use </span>}
            {typed && <span className="text-muted-foreground-2">{repo.owner}/</span>}
            <span className="font-medium">{repo.name}</span>
          </span>
          {!typed && repo.private && (
            <span className="inline-flex shrink-0 items-center gap-0.5 rounded-sm border border-border-1 px-1 text-[10px] leading-4 text-muted-foreground-2">
              <Lock className="size-2.5" />
              Private
            </span>
          )}
        </div>
        {repo.description && (
          <span className="truncate text-micro text-muted-foreground-2">{repo.description}</span>
        )}
      </div>
      {repo.defaultBranch && (
        <span className="hidden shrink-0 font-mono text-micro text-muted-foreground-3 sm:inline">
          {repo.defaultBranch}
        </span>
      )}
      {repo.updatedAt && (
        <span className="w-14 shrink-0 text-right text-micro text-muted-foreground-3 tabular-nums">
          {formatRelativeTimeAgo(repo.updatedAt)}
        </span>
      )}
      <Check
        className={cn("size-3.5 shrink-0 text-foreground transition-opacity", selected ? "opacity-100" : "opacity-0")}
      />
    </div>
  );
}

function GitHubConnectNotice({
  state,
  pending,
  onConnect,
  onRefresh,
  className,
}: {
  state: Exclude<GitHubPickerState, { kind: "loading" } | { kind: "ready" }>;
  pending: boolean;
  onConnect: () => void;
  onRefresh: () => void;
  className?: string;
}): React.JSX.Element {
  const copy =
    state.kind === "unavailable"
      ? {
          title: "GitHub isn’t set up on this server",
          body: state.problem || "An admin registers the ton618 GitHub App in Settings → Integrations → GitHub.",
        }
      : state.kind === "connect"
        ? {
            title: state.reconnect ? "Reconnect GitHub" : "Connect GitHub",
            body: "Pick a repository to run in the cloud. You choose which repositories the ton618 app can reach.",
          }
        : {
            title: "Install the ton618 app on your repositories",
            body: `Signed in as @${state.login ?? "you"}. Choose the repositories the app may reach on GitHub.`,
          };
  return (
    <div
      data-slot="github-connect"
      className={cn("flex flex-col justify-center gap-3 rounded-lg border border-border-1 bg-card p-4", PICKER_HEIGHT, className)}
    >
      <div className="flex items-start gap-3">
        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section">
          <GitHubLogo size={16} />
        </span>
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">{copy.title}</span>
          <span className="text-caption leading-relaxed text-muted-foreground-2">{copy.body}</span>
        </div>
      </div>
      {state.kind !== "unavailable" && (
        <div className="flex items-center gap-2 pl-11">
          <Button variant="outline" type="button" size="sm" onClick={onConnect} disabled={pending}>
            <GitHubLogo size={12} />
            <span className={pending ? "ton-shimmer" : undefined}>
              {state.kind === "install" ? "Add repositories on GitHub" : copy.title}
            </span>
          </Button>
          <Button type="button" size="sm" variant="ghost" onClick={onRefresh} disabled={pending}>
            <RefreshCw className="size-3" />
            <span>Refresh</span>
          </Button>
        </div>
      )}
    </div>
  );
}
