import * as React from "react";
import {
  AlertTriangle,
  ArrowUpLeft,
  Check,
  ChevronRight,
  Folder,
  FolderGit2,
  FolderOpen,
  MoreHorizontal,
  X,
} from "lucide-react";
import {
  usePlatform,
  useTargetDirs,
  type DirEntry,
  type ExecutionTarget,
} from "@ton618/core";
import {
  DotGridLoader,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
  PROPERTY_CHIP_STATIC,
  Pressable,
  cn,
} from "@ton618/ui";
import { compactPath } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { useDebouncedValue } from "./combobox";
import {
  asDir,
  basenameOfPath,
  filterFolders,
  homeFromEntries,
  parentDir,
  shortRemote,
  splitBrowseInput,
} from "./new-project-model";
import {
  addPicks,
  folderKey,
  makePrimaryPick,
  nestedPicks,
  pickCounter,
  togglePick,
} from "./project-folders-model";
import {
  MobileBack,
  PaletteFooter,
  PaletteInput,
  PrimaryButton,
  ROW,
  SkeletonRows,
  listKeys,
  useCursor,
  useScrollActive,
} from "./new-project-palette";

export type FolderStepMode = "create" | "add" | "location" | "locate";

export function FolderStep({
  target,
  multi,
  max,
  taken,
  mode,
  subject,
  initialPicks,
  pending,
  onPick,
  onBack,
}: {
  target: ExecutionTarget;
  /** Checkboxes: several folders for one project (TON-194). Not when adding a machine or locating. */
  multi: boolean;
  /** How many folders may be ticked (10, or the room an existing project has left). */
  max: number;
  /** Folders the project already has on this machine (can't be ticked again). */
  taken: readonly string[];
  mode: FolderStepMode;
  /** The project (add) or folder (locate) name, for the action label. */
  subject?: string;
  /** Folders picked earlier (back from the Create sheet keeps them). */
  initialPicks?: readonly string[];
  pending: boolean;
  onPick: (paths: string[]) => void;
  onBack: () => void;
}): React.JSX.Element {
  const platform = usePlatform();
  const [input, setInput] = React.useState("~/");
  const [picks, setPicks] = React.useState<string[]>(() => [
    ...(initialPicks ?? []),
  ]);
  const [limitHint, setLimitHint] = React.useState(false);
  const [home, setHome] = React.useState<string | undefined>();
  const listRef = React.useRef<HTMLDivElement>(null);
  const { dir, filter } = splitBrowseInput(input);
  const query = useDebouncedValue(dir, 120);
  const dirsQuery = useTargetDirs(target.id, query, 100, {
    staleTime: 15_000,
    retry: false,
    placeholderData: (prev) => prev,
  });
  React.useEffect(() => {
    if (query === "~/" && dirsQuery.data && !home)
      setHome(homeFromEntries(dirsQuery.data));
  }, [query, dirsQuery.data, home]);
  React.useEffect(() => {
    if (!limitHint) return;
    const t = window.setTimeout(() => setLimitHint(false), 2400);
    return () => window.clearTimeout(t);
  }, [limitHint]);

  const entries = React.useMemo(() => {
    const listed = (dirsQuery.data ?? []).filter(
      (e) => !e.name.startsWith("."),
    );
    return filterFolders(listed, filter);
  }, [dirsQuery.data, filter]);
  const up = parentDir(dir, home);
  // Row 0 is ".." when there is a parent.
  const rows: (DirEntry | "up")[] = [
    ...(up ? (["up"] as const) : []),
    ...entries,
  ];
  const cursor = useCursor(rows.length, `${dir}\u0000${filter}`);
  useScrollActive(listRef, cursor.active);

  const offline =
    target.status !== "online" ||
    (dirsQuery.error as { status?: number } | null)?.status === 503;
  const loading = dirsQuery.isPending || (dirsQuery.isFetching && query !== dir);
  const takenKeys = React.useMemo(
    () => new Set(taken.map((t) => folderKey(t, home))),
    [taken, home],
  );
  const isTaken = (path: string) =>
    takenKeys.has(folderKey(path, home)) ||
    takenKeys.has(folderKey(compactHome(path, home), home));
  const nested = React.useMemo(() => nestedPicks(picks, home), [picks, home]);
  const atLimit = picks.length >= max;
  // The native dialog lists this computer's folders: offer it only for this computer's target.
  const thisComputer = useIsThisComputer(target);
  const canNative = multi && Boolean(platform.pickDirectories) && thisComputer;

  const open = (row: DirEntry | "up" | undefined) => {
    if (!row) return;
    if (row === "up") {
      if (up) setInput(up);
      return;
    }
    setInput(asDir(compactHome(row.path, home)));
  };
  const toggle = (row: DirEntry | "up" | undefined) => {
    if (!multi || !row || row === "up" || isTaken(row.path)) return;
    const path = compactHome(row.path, home);
    const r = togglePick(picks, path, max, home);
    if (r.kind === "limit") setLimitHint(true);
    else setLimitHint(false);
    setPicks(r.picks);
  };
  const browseNative = async () => {
    if (!platform.pickDirectories) return;
    const picked = await platform.pickDirectories({
      defaultPath: home ? `${home}/${dir.replace(/^~\/?/, "")}` : undefined,
      title: "Add folders",
    });
    if (picked.length === 0) return;
    const fresh = picked
      .map((p) => compactHome(p, home))
      .filter((p) => !isTaken(p));
    const r = addPicks(picks, fresh, max, home);
    setPicks(r.picks);
    setLimitHint(r.skipped > 0);
  };
  const select = () => {
    if (pending) return;
    if (picks.length > 0) {
      onPick(picks);
      return;
    }
    const row = rows[cursor.active];
    if (row && row !== "up" && filter) {
      onPick([row.path]);
      return;
    }
    // Nothing ticked or highlighted below the folder: the folder being browsed.
    onPick([dir.replace(/\/+$/, "") || "/"]);
  };

  const browsed = basenameOfPath(dir) || dir;
  const selectLabel =
    mode === "locate"
      ? `Use ${browsed} for ${subject ?? "this folder"}`
      : mode === "add"
        ? picks.length > 1
          ? `Add ${picks.length} folders`
          : `Add ${basenameOfPath(picks[0] ?? dir) || browsed}`
        : picks.length > 1
          ? `Use ${picks.length} folders`
          : picks.length === 1
            ? `Select ${basenameOfPath(picks[0]!)}`
            : `Select ${browsed}`;

  return (
    <>
      <PaletteInput
        icon={<Folder className="size-4 shrink-0 text-muted-foreground-2" />}
        value={input}
        onChange={(e) => setInput(e.target.value)}
        onKeyDown={(e) => {
          if (
            e.key === " " &&
            !filter &&
            rows[cursor.active] &&
            rows[cursor.active] !== "up" &&
            multi
          ) {
            e.preventDefault();
            toggle(rows[cursor.active]);
            return;
          }
          if (
            e.key === "Backspace" &&
            !filter &&
            up &&
            input.endsWith("/") &&
            input.length > 2
          ) {
            e.preventDefault();
            setInput(up);
            return;
          }
          listKeys(e, cursor, {
            enter: () => open(rows[cursor.active]),
            modEnter: select,
          });
        }}
        aria-label={`Folder on ${target.name}`}
        className="font-mono text-label"
      />
      {multi && picks.length > 0 && (
        <FolderPickChips
          picks={picks}
          nested={nested}
          onRemove={(p) => {
            setPicks((c) => c.filter((x) => x !== p));
            setLimitHint(false);
          }}
          onMakePrimary={(p) => setPicks((c) => makePrimaryPick(c, p))}
          primaryLabel={mode === "add" ? undefined : "Primary"}
        />
      )}
      <div className="flex items-center gap-2 px-4 pt-2.5 pb-1 text-caption text-muted-foreground-2">
        <DevboxKindIcon
          kind={getDevboxKind(target)}
          className="size-3.5 shrink-0"
        />
        <span className="min-w-0 truncate">
          {target.name} · {compactPath(dir.replace(/\/+$/, "") || "/") || "~"}
        </span>
        {dirsQuery.isFetching && !loading && (
          <DotGridLoader size={9} label="Refreshing folders" className="shrink-0" />
        )}
        {multi && (
          <span
            data-slot="folder-pick-counter"
            className="ml-auto shrink-0 tabular-nums text-muted-foreground-3"
          >
            {limitHint
              ? `Up to ${max} ${max === 1 ? "folder" : "folders"}`
              : pickCounter(picks.length, max)}
          </span>
        )}
      </div>
      <div
        ref={listRef}
        role="listbox"
        aria-label="Folders"
        aria-multiselectable={multi || undefined}
        className="no-scrollbar flex h-[min(340px,48dvh)] flex-col overflow-y-auto p-1.5 pt-0 max-sm:h-auto max-sm:flex-1"
      >
        {offline ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">
            {target.name} is offline.
          </div>
        ) : loading && !dirsQuery.data ? (
          <SkeletonRows count={7} />
        ) : dirsQuery.isError ? (
          <div className="px-3 py-4 text-caption text-muted-foreground-2">
            Couldn’t list folders here. You can still type a path.
          </div>
        ) : (
          <>
            {rows.map((row, i) => {
              const active = cursor.active === i;
              if (row === "up") {
                return (
                  <div
                    key=".."
                    role="option"
                    aria-selected={active}
                    data-index={i}
                    onMouseMove={() => !active && cursor.setActive(i)}
                    onClick={() => open(row)}
                    className={cn(ROW, active && "bg-popover-hover")}
                  >
                    <ArrowUpLeft className="size-4 shrink-0 text-muted-foreground-2" />
                    <span className="text-foreground">..</span>
                  </div>
                );
              }
              const shown = compactHome(row.path, home);
              const already = isTaken(row.path);
              const pickIdx = picks.findIndex(
                (p) => folderKey(p, home) === folderKey(shown, home),
              );
              const isChecked = pickIdx >= 0;
              const blocked = !isChecked && (already || atLimit);
              const remote = shortRemote(row.remoteUrl);
              return (
                <div
                  key={row.path}
                  role="option"
                  aria-selected={active}
                  aria-checked={multi ? isChecked : undefined}
                  data-index={i}
                  onMouseMove={() => !active && cursor.setActive(i)}
                  onClick={() => open(row)}
                  className={cn(ROW, active && "bg-popover-hover")}
                >
                  {row.isGitRepo ? (
                    <FolderGit2 className="size-4 shrink-0 text-muted-foreground-1" />
                  ) : (
                    <Folder className="size-4 shrink-0 text-muted-foreground-2" />
                  )}
                  <span className="min-w-0 flex-1 truncate text-foreground">
                    {row.name}
                  </span>
                  <span className="max-w-[45%] shrink-0 truncate text-caption text-muted-foreground-3">
                    {already
                      ? "In this project"
                      : remote ||
                        (row.isGitRepo
                          ? row.branch
                            ? `git · ${row.branch}`
                            : "git"
                          : "No git remote")}
                  </span>
                  {multi && (
                    <Pressable
                      type="button"
                      role="checkbox"
                      aria-checked={isChecked}
                      aria-disabled={blocked || undefined}
                      aria-label={`Select ${row.name}`}
                      title={
                        already
                          ? "Already in this project"
                          : blocked
                            ? `Up to ${max} folders`
                            : undefined
                      }
                      tabIndex={-1}
                      onClick={(e) => {
                        e.stopPropagation();
                        toggle(row);
                        if (blocked && !already) setLimitHint(true);
                      }}
                      className={cn(
                        "grid size-4 shrink-0 cursor-pointer place-items-center rounded-[4px] border transition-colors max-sm:size-5",
                        isChecked
                          ? "border-tint bg-tint text-tint-text"
                          : "border-border-2 bg-field-bg",
                        blocked && "cursor-not-allowed opacity-40",
                      )}
                    >
                      {isChecked && <Check className="size-3" strokeWidth={2.5} />}
                    </Pressable>
                  )}
                  <ChevronRight className="size-3.5 shrink-0 text-muted-foreground-3 sm:hidden" />
                </div>
              );
            })}
            {entries.length === 0 && (
              <div className="px-3 py-3 text-caption text-muted-foreground-2">
                {filter ? "No folder matches." : "No folders here."}
              </div>
            )}
          </>
        )}
      </div>
      <PaletteFooter
        hints={
          multi
            ? [
                { keys: "Space", label: "Tick" },
                { keys: "↵", label: "Open" },
                { keys: "Esc", label: "Back" },
              ]
            : [
                { keys: "↵", label: "Open" },
                { keys: "Esc", label: "Back" },
              ]
        }
        action={
          <>
            <MobileBack onBack={onBack} />
            {canNative && (
              <Pressable
                type="button"
                onClick={() => void browseNative()}
                className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption text-muted-foreground-1 transition-colors outline-none hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover max-sm:hidden"
              >
                <FolderOpen className="size-3.5" />
                Browse…
              </Pressable>
            )}
            <PrimaryButton onClick={select} pending={pending} disabled={offline}>
              {selectLabel}
            </PrimaryButton>
          </>
        }
      />
    </>
  );
}

/**
 * Whether target is the computer this desktop app runs on: the built-in Local Machine of a local
 * server, or the paired device whose node is this app's own (signed in to a remote server).
 */
function useIsThisComputer(target: ExecutionTarget): boolean {
  const platform = usePlatform();
  const [nodeId, setNodeId] = React.useState<string | null | undefined>(
    undefined,
  );
  const desktopAuth = platform.desktopAuth;
  React.useEffect(() => {
    if (!desktopAuth) return;
    let alive = true;
    desktopAuth
      .getConnection()
      .then(
        (c) =>
          alive && setNodeId(c?.mode === "remote" ? (c.nodeId ?? null) : null),
      )
      .catch(() => alive && setNodeId(null));
    return () => {
      alive = false;
    };
  }, [desktopAuth]);
  if (!platform.isDesktop) return false;
  if (nodeId) return target.nodeId === nodeId;
  return target.id === "local-target";
}

/**
 * The picked folders as removable chips above the list (TON-194), in selection order. The first is
 * the primary (the thread working directory) and says so; any chip can become primary from its ⋯.
 * A folder inside another picked folder carries a quiet warning.
 */
function FolderPickChips({
  picks,
  nested,
  primaryLabel,
  onRemove,
  onMakePrimary,
}: {
  picks: readonly string[];
  nested: ReadonlyMap<string, string>;
  /** Shown on the first chip; undefined when adding to a project (its primary stays). */
  primaryLabel?: string;
  onRemove: (path: string) => void;
  onMakePrimary: (path: string) => void;
}): React.JSX.Element {
  return (
    <div
      data-slot="folder-pick-chips"
      className="flex flex-wrap gap-1.5 border-b-[0.5px] border-border-1 px-4 py-2.5"
    >
      {picks.map((p, i) => {
        const overlap = nested.get(p);
        const primary = i === 0 && Boolean(primaryLabel);
        return (
          <span
            key={p}
            data-slot="folder-pick-chip"
            title={overlap ? `Overlaps ${overlap}` : p}
            className={cn(
              PROPERTY_CHIP_STATIC,
              "h-6 max-w-[220px] gap-1 pr-0.5 pl-1.5 font-normal",
            )}
          >
            {overlap ? (
              <AlertTriangle
                className="size-3 shrink-0 text-warning-fg"
                aria-label={`Inside ${overlap}`}
              />
            ) : (
              <Folder className="size-3 shrink-0 text-muted-foreground-2" />
            )}
            <span className="min-w-0 truncate">{basenameOfPath(p) || p}</span>
            {primary && (
              <span className="shrink-0 text-micro text-muted-foreground-2">
                {primaryLabel}
              </span>
            )}
            {primaryLabel && picks.length > 1 && !primary ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Pressable
                      type="button"
                      aria-label={`More for ${basenameOfPath(p)}`}
                      className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-2 outline-none hover:bg-secondary hover:text-foreground aria-expanded:bg-secondary"
                    />
                  }
                >
                  <MoreHorizontal className="size-3" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-44">
                  <DropdownMenuItem onClick={() => onMakePrimary(p)}>
                    Make primary
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    variant="destructive"
                    onClick={() => onRemove(p)}
                  >
                    Remove
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : (
              <Pressable
                type="button"
                aria-label={`Remove ${basenameOfPath(p)}`}
                onClick={() => onRemove(p)}
                className="inline-flex size-5 shrink-0 cursor-pointer items-center justify-center rounded-[3px] text-muted-foreground-2 outline-none hover:bg-secondary hover:text-foreground"
              >
                <X className="size-3" />
              </Pressable>
            )}
          </span>
        );
      })}
    </div>
  );
}

/** "/Users/me/dev" → "~/dev" when home is known, so the input stays short. */
function compactHome(path: string, home?: string): string {
  if (home && (path === home || path.startsWith(`${home}/`)))
    return `~${path.slice(home.length)}`;
  return path;
}
