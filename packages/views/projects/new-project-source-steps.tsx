import * as React from "react";
import { Check, Plus, Search } from "lucide-react";
import {
  useCodeProvider,
  useGitHubIntegration,
  useGitHubIntegrationRepos,
  type ExecutionTarget,
  type GitHubIntegrationRepo,
  type ProjectScope,
} from "@ton618/core";
import { Button, GitHubLogo, Pressable, Skeleton, cn } from "@ton618/ui";
import { formatRelativeTimeAgo } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind, getDevboxSubtitle } from "../devboxes/devbox-utils";
import { THEN_NEW_PROJECT } from "../settings/integrations/use-open-github";
import { gitHubPickerState, parseRepoInput } from "./github-repository-model";
import {
  filterByLabel,
  gitHubSourceHint,
  type MachinePurpose,
} from "./new-project-model";
import { DisabledInfoIcon, PERSONAL_ONLY_FOLDER_TOOLTIP } from "./new-project-scope";
import type { ProjectSource, SourceRowState } from "./project-sources";
import {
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

export function SourceStep({
  sources,
  machines,
  machinesLoading,
  onPick,
  onBack,
  onClose,
  onSetUp,
  scope = "personal",
  scopeBadge,
  startAt,
  onStarted,
}: {
  /** Goes on to this source by itself, as soon as it is known whether it can be picked. */
  startAt?: string;
  onStarted?: () => void;
  /** The same ones as long as this shows: each brings a hook. */
  sources: readonly ProjectSource[];
  /** Scope picked in Step 1: Workspace disables personal-only machine sources. */
  scope?: ProjectScope;
  /** Quiet breadcrumb pill shown in the header bar. */
  scopeBadge?: React.ReactNode;
  /** The person's own. */
  machines: readonly ExecutionTarget[];
  machinesLoading?: boolean;
  onPick: (source: ProjectSource) => void;
  onBack?: () => void;
  onClose?: () => void;
  /** Opens the page on which a source is set up. */
  onSetUp: (path: string) => void;
}): React.JSX.Element {
  const offered: (SourceRowState & { source: ProjectSource; label: string; disabledReason?: string })[] = [];
  for (const source of sources) {
    const row = source.useRow ? source.useRow({ machines, machinesLoading }) : {};
    if (row) {
      const disabledReason = scope === "workspace" && source.personalOnly ? PERSONAL_ONLY_FOLDER_TOOLTIP : undefined;
      offered.push({ ...row, source, label: source.label, disabledReason });
    }
  }
  const [query, setQuery] = React.useState("");
  const rows = filterByLabel(offered, query);
  const cursor = useCursor(rows.length, `${query}\u0000${scope}`);
  const firstEnabled = rows.findIndex((r) => !r.disabledReason);
  React.useEffect(() => {
    if (firstEnabled >= 0 && rows[cursor.active]?.disabledReason) {
      cursor.setActive(firstEnabled);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- keep cursor off disabled rows when list changes
  }, [firstEnabled, query, scope]);
  const move = (delta: number) => {
    if (rows.length === 0) return;
    for (let step = 1; step <= rows.length; step++) {
      const candidate = (cursor.active + delta * step + rows.length) % rows.length;
      if (!rows[candidate]?.disabledReason) {
        cursor.setActive(candidate);
        return;
      }
    }
  };
  const pick = (row: (typeof rows)[number] | undefined) => {
    if (!row || row.disabledReason) return;
    if (row.setUpAt) onSetUp(row.setUpAt);
    else onPick(row.source);
  };

  const start = startAt === undefined ? undefined : offered.find((row) => row.source.id === startAt);
  const waits = Boolean(start?.loading);
  React.useEffect(() => {
    if (startAt === undefined || waits) return;
    onStarted?.();
    if (start && !start.setUpAt && !start.disabledReason) onPick(start.source);
    else if (start && !start.disabledReason) cursor.setActive(offered.indexOf(start));
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the answer is there
  }, [startAt, waits]);
  if (startAt !== undefined) return <StepPlaceholder />;

  const leave = onBack ?? onClose;
  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        trailing={scopeBadge}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) =>
          listKeys(e, { move }, {
            enter: () => pick(rows[cursor.active]),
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
        {rows.map((row, i) => {
          const disabled = Boolean(row.disabledReason);
          const selected = !disabled && cursor.active === i;
          if (disabled) {
            return (
              <div
                key={row.source.id}
                className={cn(ROW, "cursor-not-allowed")}
              >
                <div
                  role="option"
                  aria-selected={false}
                  aria-disabled="true"
                  data-index={i}
                  onClick={() => pick(row)}
                  className="flex min-w-0 flex-1 items-center gap-3 opacity-55"
                >
                  <span className="grid size-4 shrink-0 place-items-center text-muted-foreground-1">
                    {row.source.icon}
                  </span>
                  <span className="min-w-0 flex-1 truncate text-foreground">
                    {row.label}
                  </span>
                  <span className="shrink-0 text-caption text-muted-foreground-2">
                    Personal only
                  </span>
                </div>
                <DisabledInfoIcon text={row.disabledReason!} />
              </div>
            );
          }
          return (
            <div
              key={row.source.id}
              role="option"
              aria-selected={selected}
              data-index={i}
              onMouseMove={() => cursor.active !== i && cursor.setActive(i)}
              onClick={() => pick(row)}
              className={cn(ROW, selected && "bg-popover-hover")}
            >
              <span className="grid size-4 shrink-0 place-items-center text-muted-foreground-1">
                {row.source.icon}
              </span>
              <span className="min-w-0 flex-1 truncate text-foreground">
                {row.label}
              </span>
              {row.loading ? (
                <Skeleton className="h-3 w-24" />
              ) : (
                <span className="shrink-0 truncate text-caption text-muted-foreground-2 tabular-nums">
                  {row.hint}
                </span>
              )}
            </div>
          );
        })}
        {rows.length === 0 && (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">
            No source matches.
          </div>
        )}
      </div>
      <PaletteFooter
        hints={[
          { keys: "↵", label: "Open" },
          { keys: "Esc", label: onBack ? "Back" : "Close" },
        ]}
        action={leave ? <MobileBack onBack={leave} /> : undefined}
      />
    </>
  );
}

/** As high as a step with a list, for the moment in which it isn't known yet which one it is. */
function StepPlaceholder(): React.JSX.Element {
  return (
    <div aria-hidden="true" data-slot="new-project-placeholder">
      <div className="flex h-12 items-center border-b-[0.5px] border-border-1 px-4">
        <Skeleton className="h-3.5 w-40" />
      </div>
      <div className="p-1.5">
        <SkeletonRows count={6} />
      </div>
      <div className="h-11 border-t-[0.5px] border-border-1" />
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* GitHub                                                                      */
/* -------------------------------------------------------------------------- */

const GITHUB_SET_UP = `/settings/account/integrations/github?${THEN_NEW_PROJECT}`;

/** null: the server takes its repositories from somewhere else, or from nowhere (TON-534). */
export function useGitHubRow(): SourceRowState | null {
  const host = useCodeProvider();
  const integration = useGitHubIntegration({ staleTime: 30_000, retry: false });
  const gh = gitHubPickerState(integration.data, integration.isLoading);
  const reposQuery = useGitHubIntegrationRepos("", undefined, {
    enabled: gh.kind === "ready",
  });
  const login =
    integration.data?.account?.login ??
    integration.data?.installations[0]?.account;
  if (!host.loading && !host.failed && host.provider?.id !== "github") return null;
  return {
    hint: gitHubSourceHint(gh.kind === "ready" ? { ...gh, login, repoCount: reposQuery.data?.length } : gh),
    loading: host.loading || gh.kind === "loading",
    setUpAt: gh.kind === "ready" || gh.kind === "loading" ? undefined : GITHUB_SET_UP,
  };
}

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
  scopeBadge,
}: {
  onPick: (repo: NonNullable<NewProjectDraft["repo"]>) => void;
  onBack: () => void;
  scopeBadge?: React.ReactNode;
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
    const typed = parseRepoInput(query); // also an address, which finds its repository in the list
    const q = (typed?.fullName ?? query).trim().toLowerCase();
    // Exactly the one that was typed stands first: Enter must never take "other-acme/web" for "acme/web".
    const exact = repos.find((r) => r.fullName.toLowerCase() === q);
    const list = q
      ? repos.filter((r) => r !== exact && r.fullName.toLowerCase().includes(q))
      : repos;
    const typedRow = exact
      ? [exact]
      : typed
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
        trailing={scopeBadge}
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
  shared,
  loading,
  failed,
  selectedId,
  title,
  exclude,
  scopeBadge,
  onPick,
  onBack,
  onAddDevice,
}: {
  machines: readonly ExecutionTarget[];
  /** Those of them that are somebody else's: the list says so. */
  shared?: readonly ExecutionTarget[];
  loading: boolean;
  /** They couldn't be loaded: asks again. */
  failed?: () => void;
  purpose: MachinePurpose;
  selectedId?: string;
  title: string;
  exclude?: ReadonlySet<string>;
  scopeBadge?: React.ReactNode;
  onPick: (target: ExecutionTarget) => void;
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
  // Nothing can be picked, also not with the keys, before it stands there with whose it is.
  const items: ExecutionTarget[] = loading ? [] : list;
  const selectable = (it: ExecutionTarget) => it.status === "online";
  const firstSelectable = Math.max(
    0,
    items.findIndex((it) => it.id === selectedId && selectable(it)),
  );
  const cursor = useCursor(items.length, query);
  React.useEffect(() => {
    cursor.setActive(firstSelectable);
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when the list is there
  }, [loading]);
  const pick = (it: ExecutionTarget | undefined) => {
    if (it && selectable(it)) onPick(it);
  };

  return (
    <>
      <PaletteInput
        icon={<Search className="size-4 shrink-0 text-muted-foreground-2" />}
        trailing={scopeBadge}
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
            const online = it.status === "online";
            const selected = it.id === selectedId;
            return (
              <div
                key={it.id}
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
                <DevboxKindIcon
                  kind={getDevboxKind(it)}
                  className="size-4 shrink-0 text-muted-foreground-1"
                />
                <span className="min-w-0 flex-1 truncate">
                  <span className="text-foreground">{it.name}</span>
                  <span className="ml-2 text-caption text-muted-foreground-3">
                    {shared?.includes(it) ? "Shared" : getDevboxSubtitle(it)}
                  </span>
                </span>
                <span className="flex shrink-0 items-center gap-1.5 text-caption text-muted-foreground-2">
                  <StatusDot online={online} />
                  {online ? "Online" : "Offline"}
                </span>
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
        {!loading && (items.length === 0 || failed) && (
          <div className="flex items-center gap-3 px-3 py-3 text-caption text-muted-foreground-2">
            <span className="flex-1">
              {failed ? "Your machines couldn’t be loaded." : machines.length === 0 ? "No machine yet." : "No machine matches."}
            </span>
            {failed && <Button variant="outline" size="xs" onClick={failed}>Try again</Button>}
          </div>
        )}
        {!loading && !failed && (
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
