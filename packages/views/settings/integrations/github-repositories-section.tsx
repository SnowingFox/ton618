import * as React from "react";
import { ChevronDown, ExternalLink, Lock, Search } from "lucide-react";
import {
  useGitHubIntegrationRepos,
  usePlatform,
  type GitHubIntegration,
  type GitHubIntegrationRepo,
} from "@ton618/core";
import { Button, DotGridLoader, Input, SettingsCard, SettingsSection, Skeleton } from "@ton618/ui";

const REPO_PAGE = 20;

/** The repositories the person and the app both reach, searchable. */
export function RepositoriesSection({ data }: { data: GitHubIntegration }): React.JSX.Element | null {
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
  if (!data.account?.connected || data.installations.length === 0) return null;

  const list = repos.data ?? [];
  const visible = list.slice(0, shown);
  return (
    <SettingsSection title="Repositories" description="What agents working for you can use, with the access you have on GitHub">
      <SettingsCard>
        <div className="flex h-10 items-center gap-2 px-3">
          <Search className="size-3.5 shrink-0 text-muted-foreground-2" />
          <Input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder="Search repositories"
            aria-label="Search repositories"
            className="h-full rounded-none border-0 bg-transparent px-0 text-caption focus-visible:ring-0 max-md:text-[16px] [&::-webkit-search-cancel-button]:hidden"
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
