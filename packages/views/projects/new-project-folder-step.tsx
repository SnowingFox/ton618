import * as React from "react";
import {
  ArrowUpLeft,
  Check,
  ChevronRight,
  Folder,
  FolderGit2,
  FolderOpen,
} from "lucide-react";
import {
  useApi,
  usePlatform,
  useTargetDirs,
  type DirEntry,
  type ExecutionTarget,
} from "@ton618/core";
import { DotGridLoader, Pressable, cn } from "@ton618/ui";
import { compactPath } from "../common/format";
import { DevboxKindIcon } from "../devboxes/devbox-kind-icon";
import { getDevboxKind } from "../devboxes/devbox-utils";
import { useDebouncedValue } from "./combobox";
import { FolderPickChips } from "./folder-pick-chips";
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
  findDirEntryByPath,
  folderKey,
  isSelectableGitFolder,
  makePrimaryPick,
  nestedPicks,
  pickCounter,
  resolveGitOnlyFolderSelection,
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
  gitOnly,
  subject,
  initialPicks,
  scopeBadge,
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
  /**
   * What the project starts in has to be a Git repository. Not when locating or adding a machine, so that legacy
   * plain-folder projects can still be located, mapped, or repaired across devices (M7).
   */
  gitOnly: boolean;
  /** The project (add) or folder (locate) name, for the action label. */
  subject?: string;
  /** Folders picked earlier (back from the Create sheet keeps them). */
  initialPicks?: readonly string[];
  scopeBadge?: React.ReactNode;
  pending: boolean;
  onPick: (paths: string[]) => void;
  onBack: () => void;
}): React.JSX.Element {
  const api = useApi();
  const platform = usePlatform();
  const [input, setInput] = React.useState("~/");
  const [picks, setPicks] = React.useState<string[]>(() => [
    ...(initialPicks ?? []),
  ]);
  const [limitHint, setLimitHint] = React.useState(false);
  const [gitOnlyNotice, setGitOnlyNotice] = React.useState<string | null>(null);
  const [verifying, setVerifying] = React.useState(false);
  const [home, setHome] = React.useState<string | undefined>();
  const [gitStatusByKey, setGitStatusByKey] = React.useState<
    Record<string, boolean>
  >({});
  const prevTargetIdRef = React.useRef(target.id);
  React.useEffect(() => {
    if (prevTargetIdRef.current !== target.id) {
      prevTargetIdRef.current = target.id;
      // Clear picks and cached git status when switching targets so Machine A picks never leak to B (M6).
      setPicks([]);
      setGitStatusByKey({});
      setHome(undefined);
      setInput("~/");
      setGitOnlyNotice(null);
    }
  }, [target.id]);
  const listRef = React.useRef<HTMLDivElement>(null);
  const { dir, filter } = splitBrowseInput(input);
  const cleanDir = dir.replace(/\/+$/, "") || "/";
  const query = useDebouncedValue(dir, 120);
  const dirsQuery = useTargetDirs(target.id, query, 100, {
    staleTime: 15_000,
    retry: false,
    placeholderData: (prev) => prev,
  });

  // Probe the currently browsed folder itself when navigated directly (e.g. pasted path) so we
  // know whether `cleanDir` is a Git repository even without having listed its parent first.
  const browsedKey = folderKey(cleanDir, home);
  const browsedKnown = Object.prototype.hasOwnProperty.call(
    gitStatusByKey,
    browsedKey,
  );
  const canProbeSelf =
    !browsedKnown &&
    cleanDir !== "/" &&
    cleanDir !== "~" &&
    target.status === "online";
  const selfProbeQuery = useTargetDirs(target.id, cleanDir, 25, {
    enabled: canProbeSelf,
    staleTime: 15_000,
    retry: false,
  });

  React.useEffect(() => {
    if (query === "~/" && dirsQuery.data && !home) {
      setHome(homeFromEntries(dirsQuery.data));
    }
  }, [query, dirsQuery.data, home]);

  React.useEffect(() => {
    const incoming = [
      ...(dirsQuery.data ?? []),
      ...(selfProbeQuery.data ?? []),
    ];
    if (incoming.length === 0) return;
    setGitStatusByKey((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const e of incoming) {
        const k = folderKey(e.path, home);
        const val = Boolean(e.isGitRepo);
        if (next[k] !== val) {
          next[k] = val;
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  }, [dirsQuery.data, selfProbeQuery.data, home]);

  React.useEffect(() => {
    if (!limitHint) return;
    const t = window.setTimeout(() => setLimitHint(false), 2400);
    return () => window.clearTimeout(t);
  }, [limitHint]);

  React.useEffect(() => {
    if (!gitOnlyNotice) return;
    const t = window.setTimeout(() => setGitOnlyNotice(null), 3200);
    return () => window.clearTimeout(t);
  }, [gitOnlyNotice]);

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
  const isTaken = React.useCallback(
    (path: string) =>
      takenKeys.has(folderKey(path, home)) ||
      takenKeys.has(folderKey(compactHome(path, home), home)),
    [takenKeys, home],
  );
  const nested = React.useMemo(() => nestedPicks(picks, home), [picks, home]);
  const atLimit = picks.length >= max;
  // The native dialog lists this computer's folders: offer it only for this computer's target.
  const thisComputer = useIsThisComputer(target);
  const canNative = multi && Boolean(platform.pickDirectories) && thisComputer;

  const selfEntry = findDirEntryByPath(selfProbeQuery.data, cleanDir, home);
  const browsedIsGitRepo =
    gitStatusByKey[browsedKey] === true || Boolean(selfEntry?.isGitRepo);

  const selection = React.useMemo(
    () =>
      resolveGitOnlyFolderSelection({
        picks,
        filter,
        activeRow: rows[cursor.active],
        browsedDir: dir,
        browsedIsGitRepo,
        gitOnly,
        isTaken,
      }),
    [picks, filter, rows, cursor.active, dir, browsedIsGitRepo, gitOnly, isTaken],
  );
  const canSelect = selection !== null && !offline && !verifying;

  const open = (row: DirEntry | "up" | undefined) => {
    if (!row) return;
    setGitOnlyNotice(null);
    if (row === "up") {
      if (up) setInput(up);
      return;
    }
    setInput(asDir(compactHome(row.path, home)));
  };

  const toggle = (row: DirEntry | "up" | undefined) => {
    if (!multi || !row || row === "up" || isTaken(row.path)) return;
    if (gitOnly && !isSelectableGitFolder(row)) {
      setGitOnlyNotice("Only Git repository folders can be selected.");
      return;
    }
    setGitOnlyNotice(null);
    const path = compactHome(row.path, home);
    const r = togglePick(picks, path, max, home);
    if (r.kind === "limit") setLimitHint(true);
    else setLimitHint(false);
    setPicks(r.picks);
  };

  const browseNative = async () => {
    if (!platform.pickDirectories || verifying) return;
    const picked = await platform.pickDirectories({
      defaultPath: home ? `${home}/${dir.replace(/^~\/?/, "")}` : undefined,
      title: gitOnly ? "Select Git repository folders" : "Add folders",
    });
    if (picked.length === 0) return;
    if (!gitOnly) {
      const fresh = picked
        .map((p) => compactHome(p, home))
        .filter((p) => !isTaken(p));
      const r = addPicks(picks, fresh, max, home);
      setPicks(r.picks);
      setLimitHint(r.skipped > 0);
      return;
    }
    setVerifying(true);
    setGitOnlyNotice(null);
    try {
      const verifiedGit: string[] = [];
      let rejectedCount = 0;
      for (const raw of picked) {
        const clean = raw.replace(/\/+$/, "") || "/";
        const compact = compactHome(clean, home);
        if (isTaken(compact)) continue;
        const listed = await api
          .listTargetDirs(target.id, clean, 25)
          .catch(() => [] as DirEntry[]);
        const match = findDirEntryByPath(listed, clean, home);
        if (match?.isGitRepo) {
          verifiedGit.push(compact);
        } else {
          rejectedCount++;
        }
      }
      if (verifiedGit.length > 0) {
        const r = addPicks(picks, verifiedGit, max, home);
        setPicks(r.picks);
        setLimitHint(r.skipped > 0);
      }
      if (rejectedCount > 0) {
        setGitOnlyNotice(
          rejectedCount === 1
            ? "Skipped a folder that is not a Git repository."
            : `Skipped ${rejectedCount} folders that are not Git repositories.`,
        );
      }
    } finally {
      setVerifying(false);
    }
  };

  const select = () => {
    if (pending || verifying || offline) return;
    if (!selection) {
      if (gitOnly) setGitOnlyNotice("Select a Git repository folder.");
      return;
    }
    onPick(selection.paths);
  };

  const browsed = basenameOfPath(dir) || dir;
  const labelName = selection
    ? basenameOfPath(selection.labelTarget) || browsed
    : browsed;
  const selectLabel =
    mode === "locate"
      ? `Use ${labelName} for ${subject ?? "this folder"}`
      : mode === "add"
        ? picks.length > 1
          ? `Add ${picks.length} folders`
          : `Add ${labelName}`
        : picks.length > 1
          ? `Use ${picks.length} folders`
          : picks.length === 1
            ? `Select ${basenameOfPath(picks[0]!)}`
            : `Select ${labelName}`;

  return (
    <>
      <PaletteInput
        icon={<Folder className="size-4 shrink-0 text-muted-foreground-2" />}
        trailing={scopeBadge}
        value={input}
        onChange={(e) => {
          setInput(e.target.value);
          setGitOnlyNotice(null);
        }}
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
          {target.name} · {compactPath(cleanDir) || "~"}
        </span>
        {(dirsQuery.isFetching && !loading) || verifying ? (
          <DotGridLoader
            size={9}
            label={verifying ? "Checking Git folders" : "Refreshing folders"}
            className="shrink-0"
          />
        ) : null}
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
            Couldn’t list folders here. Type a Git repository path to check it.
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
              const gitRepo = isSelectableGitFolder(row);
              const rowSelectable = !gitOnly || gitRepo;
              const pickIdx = picks.findIndex(
                (p) => folderKey(p, home) === folderKey(shown, home),
              );
              const isChecked = pickIdx >= 0;
              const blocked = !isChecked && (already || atLimit || !rowSelectable);
              const remote = shortRemote(row.remoteUrl);
              return (
                <div
                  key={row.path}
                  role="option"
                  aria-selected={active}
                  aria-checked={multi && rowSelectable ? isChecked : undefined}
                  data-index={i}
                  data-git-repo={gitRepo ? "true" : "false"}
                  onMouseMove={() => !active && cursor.setActive(i)}
                  onClick={() => open(row)}
                  className={cn(ROW, active && "bg-popover-hover")}
                >
                  {gitRepo ? (
                    <FolderGit2 className="size-4 shrink-0 text-muted-foreground-1" />
                  ) : (
                    <Folder className="size-4 shrink-0 text-muted-foreground-3" />
                  )}
                  <span
                    className={cn(
                      "min-w-0 flex-1 truncate",
                      rowSelectable ? "text-foreground" : "text-muted-foreground-1",
                    )}
                  >
                    {row.name}
                  </span>
                  <span className="max-w-[45%] shrink-0 truncate text-caption text-muted-foreground-3">
                    {already
                      ? "In this project"
                      : gitRepo
                        ? remote || (row.branch ? `git · ${row.branch}` : "git")
                        : gitOnly
                          ? "Not a git repository"
                          : "No git remote"}
                  </span>
                  {multi && rowSelectable ? (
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
                  ) : (
                    <ChevronRight
                      aria-hidden="true"
                      className="size-3.5 shrink-0 text-muted-foreground-3"
                    />
                  )}
                </div>
              );
            })}
            {entries.length === 0 && (
              <div className="px-3 py-3 text-caption text-muted-foreground-2">
                {filter
                  ? "No folder matches."
                  : browsedIsGitRepo
                    ? "Git repository ready to select."
                    : "No Git repositories in this folder."}
              </div>
            )}
          </>
        )}
      </div>
      {(gitOnlyNotice || (gitOnly && !canSelect && !offline && !loading)) && (
        <div
          role="status"
          data-slot="folder-git-only-hint"
          className="border-t-[0.5px] border-border-1 px-4 py-1.5 text-micro text-muted-foreground-2"
        >
          {gitOnlyNotice ?? "Select a Git repository folder (open a directory to browse inside)."}
        </div>
      )}
      <PaletteFooter
        hints={
          multi
            ? [
                { keys: "Space", label: "Tick repo" },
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
                disabled={verifying}
                onClick={() => void browseNative()}
                className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-md px-2 text-caption text-muted-foreground-1 transition-colors outline-none hover:bg-row-hover hover:text-foreground focus-visible:bg-row-hover disabled:opacity-40 max-sm:hidden"
              >
                <FolderOpen className="size-3.5" />
                Browse…
              </Pressable>
            )}
            <PrimaryButton
              onClick={select}
              pending={pending || verifying}
              disabled={!canSelect}
              title={!canSelect ? "Select a Git repository folder" : undefined}
            >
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

/** "/Users/me/dev" → "~/dev" when home is known, so the input stays short. */
function compactHome(path: string, home?: string): string {
  if (home && (path === home || path.startsWith(`${home}/`)))
    return `~${path.slice(home.length)}`;
  return path;
}
