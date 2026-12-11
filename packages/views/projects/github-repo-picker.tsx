import * as React from "react";
import { Check, Copy, Globe, Lock, RefreshCw, Search } from "lucide-react";
import {
  useGitHubRepos,
  useGitHubStatus,
  type GitHubRepo,
} from "@ton618/core";
import { Button, GitHubLogo, Skeleton, SpinningLoader, cn, copyText } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { useListCursor } from "./combobox";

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

export interface GitHubRepoPickerProps {
  selected: GitHubRepo | null;
  onSelect: (repo: GitHubRepo) => void;
  className?: string;
}

/**
 * Searchable list of the signed-in user's GitHub repositories (via the host `gh` CLI).
 * Handles the not-installed / signed-out states with copyable instructions.
 */
export function GitHubRepoPicker({
  selected,
  onSelect,
  className,
}: GitHubRepoPickerProps): React.JSX.Element {
  const statusQuery = useGitHubStatus({ staleTime: 60_000 });
  const status = statusQuery.data;
  const authed = Boolean(status?.authenticated);
  const reposQuery = useGitHubRepos(undefined, 100, {
    enabled: authed,
    staleTime: 60_000,
  });

  const [search, setSearch] = React.useState("");
  const listRef = React.useRef<HTMLDivElement>(null);

  const repos = reposQuery.data ?? [];
  const filtered = React.useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return repos;
    return repos.filter(
      (r) =>
        r.fullName.toLowerCase().includes(q) ||
        (r.description ?? "").toLowerCase().includes(q),
    );
  }, [repos, search]);

  const typedRepo = React.useMemo(() => {
    const parsed = parseRepoInput(search);
    if (!parsed) return null;
    return repos.some((r) => r.fullName.toLowerCase() === parsed.fullName.toLowerCase())
      ? null
      : parsed;
  }, [repos, search]);

  const items = React.useMemo(
    () => (typedRepo ? [typedRepo, ...filtered] : filtered),
    [filtered, typedRepo],
  );
  const { active, setActive, move } = useListCursor(items.length, search);

  React.useEffect(() => {
    listRef.current
      ?.querySelector<HTMLElement>(`[data-index="${active}"]`)
      ?.scrollIntoView({ block: "nearest" });
  }, [active]);

  if (statusQuery.isLoading) {
    return (
      <div className={cn("flex flex-col gap-2 rounded-lg border border-border-1 bg-card p-3", className)}>
        <Skeleton className="h-4 w-40" />
        <Skeleton className="h-4 w-64" />
      </div>
    );
  }

  if (!authed) {
    return (
      <GitHubSetupNotice
        installed={status?.installed ?? false}
        error={status?.error ?? statusQuery.error?.message}
        checking={statusQuery.isFetching}
        onRecheck={() => void statusQuery.refetch()}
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

  return (
    <div
      data-slot="github-repo-picker"
      className={cn("flex min-w-0 flex-col overflow-hidden rounded-lg border border-border-1 bg-card", className)}
    >
      <div className="flex items-center gap-2 border-b border-border-1 px-2.5">
        <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
        <input
          value={search}
          onChange={(e) => setSearch(e.target.value)}
          onKeyDown={handleKeyDown}
          placeholder="Search repositories or paste owner/repo"
          autoComplete="off"
          spellCheck={false}
          className="h-9 min-w-0 flex-1 bg-transparent text-label text-foreground outline-none placeholder:text-muted-foreground-2"
        />
        {reposQuery.isFetching ? (
          <SpinningLoader size={12} className="shrink-0 text-muted-foreground-2" />
        ) : (
          <span className="inline-flex shrink-0 items-center gap-1 text-micro text-muted-foreground-2">
            <GitHubLogo size={11} />
            {status?.username}
          </span>
        )}
      </div>

      <div ref={listRef} role="listbox" className="no-scrollbar h-[208px] overflow-y-auto p-1">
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
            <span>Couldn’t load repositories: {reposQuery.error.message}</span>
            <Button type="button" size="xs" variant="outline" onClick={() => void reposQuery.refetch()}>
              Retry
            </Button>
          </div>
        ) : items.length === 0 ? (
          <div className="flex h-full items-center justify-center px-6 text-center text-caption text-muted-foreground-2">
            No repositories match. Paste a full URL or owner/repo to clone any repository.
          </div>
        ) : (
          items.map((repo, index) => {
            const isActive = index === active;
            const isSelected = selected?.fullName === repo.fullName;
            const isTyped = typedRepo !== null && index === 0;
            return (
              <div
                key={`${isTyped ? "typed:" : ""}${repo.fullName}`}
                role="option"
                aria-selected={isSelected}
                data-index={index}
                onMouseMove={() => {
                  if (!isActive) setActive(index);
                }}
                onClick={() => onSelect(repo)}
                className={cn(
                  "flex cursor-pointer items-center gap-2.5 rounded-md px-2 py-1.5 select-none",
                  isActive && "bg-popover-hover",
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
                      {isTyped && (
                        <span className="text-muted-foreground-2">Clone </span>
                      )}
                      <span className="text-muted-foreground-2">{repo.owner}/</span>
                      <span className="font-medium">{repo.name}</span>
                    </span>
                    {!isTyped &&
                      (repo.private ? (
                        <Lock aria-label="Private" className="size-3 shrink-0 text-muted-foreground-2" />
                      ) : (
                        <Globe aria-label="Public" className="size-3 shrink-0 text-muted-foreground-3" />
                      ))}
                  </div>
                  {repo.description && (
                    <span className="truncate text-micro text-muted-foreground-2">
                      {repo.description}
                    </span>
                  )}
                </div>
                {repo.updatedAt && (
                  <span className="shrink-0 text-micro text-muted-foreground-3 tabular-nums">
                    {formatRelativeTimeAgo(repo.updatedAt)}
                  </span>
                )}
                <Check
                  className={cn(
                    "size-3.5 shrink-0 text-foreground transition-opacity",
                    isSelected ? "opacity-100" : "opacity-0",
                  )}
                />
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}

function GitHubSetupNotice({
  installed,
  error,
  checking,
  onRecheck,
  className,
}: {
  installed: boolean;
  error?: string;
  checking: boolean;
  onRecheck: () => void;
  className?: string;
}): React.JSX.Element {
  const command = installed ? "gh auth login" : "brew install gh && gh auth login";
  const [copied, setCopied] = React.useState(false);

  return (
    <div className={cn("flex flex-col gap-3 rounded-lg border border-border-1 bg-card p-4", className)}>
      <div className="flex items-start gap-3">
        <span className="flex size-8 shrink-0 items-center justify-center rounded-lg border border-border-1 bg-section">
          <GitHubLogo size={16} />
        </span>
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-label font-medium text-foreground">
            {installed ? "Sign in to GitHub" : "Install the GitHub CLI"}
          </span>
          <span className="text-caption leading-relaxed text-muted-foreground-2">
            Cloud devboxes clone from GitHub using the <code className="font-mono">gh</code> CLI
            on this machine. Run this in a terminal, then check again.
          </span>
        </div>
      </div>
      <button
        type="button"
        onClick={() =>
          void copyText(command).then((ok) => {
            if (ok) {
              setCopied(true);
              window.setTimeout(() => setCopied(false), 1500);
            }
          })
        }
        className="group flex cursor-pointer items-center gap-2 rounded-md border border-border-1 bg-section px-3 py-2 text-left"
      >
        <code className="min-w-0 flex-1 truncate font-mono text-caption text-foreground">
          $ {command}
        </code>
        {copied ? (
          <Check className="size-3.5 shrink-0 text-muted-foreground-1" />
        ) : (
          <Copy className="size-3.5 shrink-0 text-muted-foreground-2 group-hover:text-foreground" />
        )}
      </button>
      <div className="flex items-center justify-between gap-3">
        <span className="min-w-0 truncate text-micro text-muted-foreground-3" title={error}>
          {error}
        </span>
        <Button type="button" size="xs" variant="outline" onClick={onRecheck} disabled={checking}>
          <RefreshCw className={cn("size-3", checking && "animate-spin")} />
          <span>Check again</span>
        </Button>
      </div>
    </div>
  );
}
