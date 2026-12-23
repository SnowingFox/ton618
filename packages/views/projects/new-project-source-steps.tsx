import * as React from "react";
import {
  Check,
  Cloud,
  Inbox,
  Link2,
  Monitor,
  Plus,
  Search,
} from "lucide-react";
import {
  useGitHubIntegration,
  useGitHubIntegrationRepos,
  type ExecutionTarget,
  type GitHubIntegrationRepo,
} from "@ton618/core";
import { GitHubLogo, Pressable, Skeleton, cn } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind, getDevboxSubtitle } from "../devboxes/devbox-utils";
import { gitHubPickerState, parseRepoInput } from "./github-repo-picker";
import {
  filterByLabel,
  sourceRows,
  type MachinePurpose,
  type NewProjectSource,
} from "./new-project-model";
import {
  CLOUD_PROJECT_TARGET,
  MobileBack,
  PaletteFooter,
  PaletteInput,
  ROW,
  SectionLabel,
  SkeletonRows,
  StatusDot,
  listKeys,
  useCursor,
  useScrollActive,
  type NewProjectDraft,
} from "./new-project-palette";

/* -------------------------------------------------------------------------- */
/* Source                                                                      */
/* -------------------------------------------------------------------------- */

const SOURCE_ICONS: Record<NewProjectSource, React.ReactNode> = {
  github: <GitHubLogo size={15} />,
  folder: <Monitor className="size-4" />,
  "git-url": <Link2 className="size-4" />,
  empty: <Inbox className="size-4" />,
};

export function SourceStep({
  machines,
  onPick,
  onClose,
  onManageGitHub,
  scope,
}: {
  /** Personal or Workspace. */
  scope?: React.ReactNode;
  machines: readonly ExecutionTarget[];
  onPick: (source: NewProjectSource) => void;
  onClose: () => void;
  onManageGitHub: () => void;
}): React.JSX.Element {
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const gh = gitHubPickerState(integration.data, integration.isLoading);
  const reposQuery = useGitHubIntegrationRepos("", undefined, {
    enabled: gh.kind === "ready",
  });
  const login =
    integration.data?.account?.login ??
    integration.data?.installations[0]?.account;
  const [query, setQuery] = React.useState("");
  const rows = filterByLabel(
    sourceRows({
      github:
        gh.kind === "ready"
          ? { kind: "ready", login, repoCount: reposQuery.data?.length }
          : gh.kind === "install"
            ? { kind: "install", login: gh.login }
            : gh.kind === "connect"
              ? { kind: "connect" }
              : gh.kind === "unavailable"
                ? { kind: "unavailable" }
                : { kind: "loading" },
      machines,
    }),
    query,
  );
  const cursor = useCursor(rows.length, query);
  const pick = (id: NewProjectSource) => {
    if (
      id === "github" &&
      (gh.kind === "connect" ||
        gh.kind === "install" ||
        gh.kind === "unavailable")
    ) {
      onManageGitHub();
      return;
    }
    onPick(id);
  };

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, {
            enter: () => rows[cursor.active] && pick(rows[cursor.active]!.id),
          })
        }
        placeholder="Search sources"
        aria-label="Search sources"
      />
      <div
        role="listbox"
        aria-label="Where does this project live?"
        className="flex flex-col p-1.5"
      >
        <SectionLabel>Where does this project live?</SectionLabel>
        {rows.map((row, i) => (
          <div
            key={row.id}
            role="option"
            aria-selected={cursor.active === i}
            data-index={i}
            onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
            onClick={() => pick(row.id)}
            className={cn(ROW, cursor.active === i && "bg-popover-hover")}
          >
            <span className="grid size-4 shrink-0 place-items-center text-muted-foreground-1">
              {SOURCE_ICONS[row.id]}
            </span>
            <span className="min-w-0 flex-1 truncate text-foreground">
              {row.label}
            </span>
            {row.id === "github" && gh.kind === "loading" ? (
              <Skeleton className="h-3 w-24" />
            ) : (
              <span className="shrink-0 truncate text-caption text-muted-foreground-2 tabular-nums">
                {row.hint}
              </span>
            )}
          </div>
        ))}
        {rows.length === 0 && (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">
            No source matches.
          </div>
        )}
      </div>
      <PaletteFooter
        start={scope}
        hints={[
          { keys: "↵", label: "Open" },
          { keys: "Esc", label: "Close" },
        ]}
        action={
          <Pressable
            type="button"
            onClick={onClose}
            className="hidden h-10 flex-1 rounded-md border border-border-2 text-caption max-sm:inline-flex max-sm:items-center max-sm:justify-center"
          >
            Close
          </Pressable>
        }
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* GitHub                                                                      */
/* -------------------------------------------------------------------------- */

function toRepo(
  r: GitHubIntegrationRepo,
): NonNullable<NewProjectDraft["repo"]> & {
  updatedAt?: string;
  private?: boolean;
} {
  return {
    owner: r.owner,
    name: r.name,
    fullName: r.fullName,
    cloneUrl: r.cloneUrl || `https://github.com/${r.fullName}.git`,
    defaultBranch: r.defaultBranch,
    updatedAt: r.updatedAt,
    private: r.private ?? r.isPrivate,
  };
}

export function GitHubStep({
  onPick,
  onBack,
}: {
  onPick: (repo: NonNullable<NewProjectDraft["repo"]>) => void;
  onBack: () => void;
}): React.JSX.Element {
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const login = integration.data?.account?.login;
  const reposQuery = useGitHubIntegrationRepos("", undefined);
  const [query, setQuery] = React.useState("");
  const listRef = React.useRef<HTMLDivElement>(null);
  const repos = React.useMemo(() => {
    const all = (reposQuery.data ?? []).map(toRepo);
    // Yours first, then by last push.
    return all.sort((a, b) => {
      if (login) {
        const am = a.owner.toLowerCase() === login.toLowerCase();
        const bm = b.owner.toLowerCase() === login.toLowerCase();
        if (am !== bm) return am ? -1 : 1;
      }
      return (
        (Date.parse(b.updatedAt ?? "") || 0) -
        (Date.parse(a.updatedAt ?? "") || 0)
      );
    });
  }, [reposQuery.data, login]);
  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = q
      ? repos.filter((r) => r.fullName.toLowerCase().includes(q))
      : repos;
    const typed = parseRepoInput(query);
    const typedRow =
      typed &&
      !repos.some(
        (r) => r.fullName.toLowerCase() === typed.fullName.toLowerCase(),
      )
        ? [
            {
              owner: typed.owner,
              name: typed.name,
              fullName: typed.fullName,
              cloneUrl: typed.cloneUrl,
              typed: true as const,
            },
          ]
        : [];
    return [...typedRow, ...list.slice(0, 200)];
  }, [repos, query]);
  const cursor = useCursor(filtered.length, query);
  useScrollActive(listRef, cursor.active);

  return (
    <>
      <PaletteInput
        icon={<GitHubLogo size={15} className="shrink-0 text-muted-foreground-1" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, {
            enter: () =>
              filtered[cursor.active] && onPick(filtered[cursor.active]!),
          })
        }
        placeholder="Search repositories, or paste owner/repo"
        aria-label="Search repositories"
      />
      <div
        ref={listRef}
        role="listbox"
        aria-label="Repositories"
        className="no-scrollbar flex max-h-[min(360px,50dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1"
      >
        {reposQuery.isPending ? (
          <SkeletonRows count={6} />
        ) : reposQuery.isError ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">
            GitHub didn’t answer. {reposQuery.error.message}
          </div>
        ) : filtered.length === 0 ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">
            No repository matches.
          </div>
        ) : (
          filtered.map((repo, i) => (
            <div
              key={repo.fullName}
              role="option"
              aria-selected={cursor.active === i}
              data-index={i}
              onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
              onClick={() => onPick(repo)}
              className={cn(ROW, cursor.active === i && "bg-popover-hover")}
            >
              <GitHubLogo
                size={14}
                className="shrink-0 text-muted-foreground-2"
              />
              <span className="min-w-0 flex-1 truncate text-foreground">
                {"typed" in repo && (
                  <span className="text-muted-foreground-2">Use </span>
                )}
                <span className="text-muted-foreground-1">{repo.owner}/</span>
                {repo.name}
              </span>
              {"updatedAt" in repo && repo.updatedAt && (
                <span className="shrink-0 text-caption text-muted-foreground-3 tabular-nums">
                  pushed {formatRelativeTimeAgo(repo.updatedAt)}
                </span>
              )}
            </div>
          ))
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}

/* -------------------------------------------------------------------------- */
/* Machine chooser                                                             */
/* -------------------------------------------------------------------------- */

export function MachineStep({
  machines,
  loading,
  purpose,
  cloud,
  selectedId,
  title,
  exclude,
  onPick,
  onBack,
  onAddDevice,
}: {
  machines: readonly ExecutionTarget[];
  loading: boolean;
  purpose: MachinePurpose;
  cloud: boolean;
  selectedId?: string;
  title: string;
  exclude?: ReadonlySet<string>;
  onPick: (target: ExecutionTarget | "cloud") => void;
  onBack: () => void;
  onAddDevice: () => void;
}): React.JSX.Element {
  const [query, setQuery] = React.useState("");
  const list = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    return machines
      .filter((m) => !exclude?.has(m.id))
      .filter(
        (m) =>
          !q ||
          m.name.toLowerCase().includes(q) ||
          getDevboxSubtitle(m).toLowerCase().includes(q),
      )
      // Online first; stable by name.
      .sort(
        (a, b) =>
          Number(b.status === "online") - Number(a.status === "online") ||
          a.name.localeCompare(b.name),
      );
  }, [machines, query, exclude]);
  const items: (ExecutionTarget | "cloud")[] = [
    ...(cloud ? (["cloud"] as const) : []),
    ...list,
  ];
  const selectable = (it: ExecutionTarget | "cloud") =>
    it === "cloud" || it.status === "online";
  const firstSelectable = Math.max(
    0,
    items.findIndex(
      (it) =>
        (it === "cloud"
          ? selectedId === CLOUD_PROJECT_TARGET
          : it.id === selectedId) && selectable(it),
    ),
  );
  const cursor = useCursor(items.length, query);
  React.useEffect(() => {
    cursor.setActive(firstSelectable);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const pick = (it: ExecutionTarget | "cloud" | undefined) => {
    if (it && selectable(it)) onPick(it);
  };

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, cursor, { enter: () => pick(items[cursor.active]) })
        }
        placeholder="Search machines"
        aria-label="Search machines"
      />
      <div
        role="listbox"
        aria-label={title}
        className="no-scrollbar flex max-h-[min(360px,50dvh)] flex-col overflow-y-auto p-1.5 max-sm:max-h-none max-sm:flex-1"
      >
        <SectionLabel>{title}</SectionLabel>
        {loading ? (
          <SkeletonRows count={2} />
        ) : (
          items.map((it, i) => {
            const isCloud = it === "cloud";
            const online = isCloud || it.status === "online";
            const selected = isCloud
              ? selectedId === CLOUD_PROJECT_TARGET
              : it.id === selectedId;
            return (
              <div
                key={isCloud ? "cloud" : it.id}
                role="option"
                aria-selected={cursor.active === i}
                aria-disabled={!online || undefined}
                data-index={i}
                onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
                onClick={() => pick(it)}
                className={cn(
                  ROW,
                  cursor.active === i && online && "bg-popover-hover",
                  !online && "cursor-default opacity-50",
                )}
              >
                {isCloud ? (
                  <Cloud className="size-4 shrink-0 text-muted-foreground-1" />
                ) : (
                  <DevboxKindIcon
                    kind={getDevboxKind(it)}
                    className="size-4 shrink-0 text-muted-foreground-1"
                  />
                )}
                <span className="min-w-0 flex-1 truncate">
                  <span className="text-foreground">
                    {isCloud ? "Cloud" : it.name}
                  </span>
                  <span className="ml-2 text-caption text-muted-foreground-3">
                    {isCloud ? "A sandbox per thread" : getDevboxSubtitle(it)}
                  </span>
                </span>
                {!isCloud && (
                  <span className="flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
                    <StatusDot online={online} />
                    {online ? "Online" : "Offline"}
                  </span>
                )}
                <Check
                  className={cn(
                    "size-3.5 shrink-0 text-foreground",
                    selected ? "opacity-100" : "opacity-0",
                  )}
                />
              </div>
            );
          })
        )}
        {!loading && items.length === 0 && (
          <div className="flex items-center gap-3 px-3 py-3 text-caption text-muted-foreground-2">
            <span className="flex-1">
              {machines.length === 0 ? "No machine yet." : "No machine matches."}
            </span>
          </div>
        )}
        {!loading && purpose !== "location" && (
          <Pressable
            type="button"
            onClick={onAddDevice}
            className={cn(
              ROW,
              "text-muted-foreground-1 hover:bg-popover-hover hover:text-foreground",
            )}
          >
            <Plus className="size-4 shrink-0" />
            <span>Add a device</span>
          </Pressable>
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Choose" },
          { keys: "Esc", label: "Back" },
        ]}
        action={<MobileBack onBack={onBack} />}
      />
    </>
  );
}
