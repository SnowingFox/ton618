import { MAX_PROJECT_FOLDERS, type Project, type ProjectFolder } from "@ton618/core";
import { basenameOfPath, projectLocations } from "./new-project-model";

/*
 * Several folders per project (TON-194): the selection rules of the folder browser and the rows of
 * the project page's Folders card. Pure; the dialog and the card render from these.
 */

export { MAX_PROJECT_FOLDERS };

/** Normalized path for comparing two picks on one machine ("~/a/" and "~/a" are the same). */
export function folderKey(path: string, home?: string): string {
  let p = path.trim().replace(/\/+$/, "") || "/";
  if (home) {
    const h = home.replace(/\/+$/, "");
    if (p === "~") p = h;
    else if (p.startsWith("~/")) p = `${h}/${p.slice(2)}`;
  }
  return p;
}

export type PickResult =
  | { kind: "added"; picks: string[] }
  | { kind: "removed"; picks: string[] }
  | { kind: "limit"; picks: string[] };

/**
 * Ticks or unticks one folder. Order is selection order (the first pick is the primary); a folder
 * already picked is unticked; past `max` nothing changes ("limit", the row shows a quiet hint).
 */
export function togglePick(picks: readonly string[], path: string, max = MAX_PROJECT_FOLDERS, home?: string): PickResult {
  const key = folderKey(path, home);
  const idx = picks.findIndex((p) => folderKey(p, home) === key);
  if (idx >= 0) return { kind: "removed", picks: picks.filter((_, i) => i !== idx) };
  if (picks.length >= max) return { kind: "limit", picks: [...picks] };
  return { kind: "added", picks: [...picks, path] };
}

/** Adds several folders at once (native dialog), keeping order, skipping duplicates, up to `max`. */
export function addPicks(
  picks: readonly string[],
  paths: readonly string[],
  max = MAX_PROJECT_FOLDERS,
  home?: string,
): { picks: string[]; skipped: number } {
  const out = [...picks];
  let skipped = 0;
  for (const p of paths) {
    if (out.some((x) => folderKey(x, home) === folderKey(p, home))) continue;
    if (out.length >= max) {
      skipped++;
      continue;
    }
    out.push(p);
  }
  return { picks: out, skipped };
}

/** Moves a pick to the front: it becomes the primary (the thread's working directory). */
export function makePrimaryPick(picks: readonly string[], path: string): string[] {
  const idx = picks.indexOf(path);
  if (idx <= 0) return [...picks];
  return [path, ...picks.filter((_, i) => i !== idx)];
}

/**
 * Picks that sit inside (or around) another pick: they get a warning chip. Returns, per nested
 * pick, the name of the folder it overlaps with.
 */
export function nestedPicks(picks: readonly string[], home?: string): Map<string, string> {
  const out = new Map<string, string>();
  const keys = picks.map((p) => folderKey(p, home));
  for (let i = 0; i < picks.length; i++) {
    for (let j = 0; j < picks.length; j++) {
      if (i === j) continue;
      const a = keys[i]!;
      const b = keys[j]!;
      if (a === "/" || b === "/") continue;
      if (a.startsWith(`${b}/`) || b.startsWith(`${a}/`)) {
        if (!out.has(picks[i]!)) out.set(picks[i]!, basenameOfPath(picks[j]!) || picks[j]!);
      }
    }
  }
  return out;
}

/** The quiet counter under the browser: "3 selected · max 10". */
export function pickCounter(count: number, max = MAX_PROJECT_FOLDERS): string {
  return `${count} selected · max ${max}`;
}

/** Name of a new project picked from several folders: the primary folder's name. */
export function projectNameForPicks(picks: readonly string[]): string {
  const first = picks[0];
  return first ? basenameOfPath(first) || first : "";
}

/** Whether a listed directory row may be selected in the Git-only machine folder picker (TON-323). */
export function isSelectableGitFolder(entry: { isGitRepo?: boolean } | null | undefined): boolean {
  return entry?.isGitRepo === true;
}

/** Find a directory entry matching `path` (handling `~` vs absolute home paths). */
export function findDirEntryByPath<T extends { path: string }>(
  entries: readonly T[] | undefined,
  path: string,
  home?: string,
): T | undefined {
  if (!entries || entries.length === 0) return undefined;
  const want = folderKey(path, home);
  return entries.find((e) => folderKey(e.path, home) === want);
}

/**
 * Resolve what confirming the machine folder picker would select.
 * When `gitOnly` is true (new machine-folder project creation, M6/M7), enforces verified
 * Git-repository-only selection (`isGitRepo === true`). When `gitOnly` is false (locating,
 * mapping, or repairing legacy plain-folder projects), allows any existing folder.
 */
export function resolveGitOnlyFolderSelection(input: {
  picks: readonly string[];
  filter: string;
  activeRow?: { path: string; isGitRepo?: boolean } | "up";
  browsedDir: string;
  browsedIsGitRepo: boolean;
  /** True for new machine-folder project creation; false for legacy locate/add/location repair. */
  gitOnly?: boolean;
  isTaken?: (path: string) => boolean;
}): { paths: string[]; labelTarget: string } | null {
  const requireGit = input.gitOnly ?? true;
  if (input.picks.length > 0) {
    return {
      paths: [...input.picks],
      labelTarget: input.picks[0]!,
    };
  }
  const active = input.activeRow;
  if (input.filter && active && active !== "up") {
    if ((requireGit && !isSelectableGitFolder(active)) || input.isTaken?.(active.path)) {
      return null;
    }
    return { paths: [active.path], labelTarget: active.path };
  }
  const cleanDir = input.browsedDir.replace(/\/+$/, "") || "/";
  if ((requireGit && !input.browsedIsGitRepo) || input.isTaken?.(cleanDir)) {
    return null;
  }
  return { paths: [cleanDir], labelTarget: cleanDir };
}

/* -------------------------------------------------------------------------- */
/* Folders card                                                                */
/* -------------------------------------------------------------------------- */

type ProjectWithFolders = Pick<Project, "id" | "name" | "targetId" | "cwd" | "repoUrl"> & {
  locations?: Project["locations"];
  folders?: readonly ProjectFolder[];
};

/**
 * The project's folders, primary first. Older servers send no `folders`: the project's one folder
 * then stands in (its locations are its paths), so single-folder projects render the same.
 */
export function projectFolders(project: ProjectWithFolders): ProjectFolder[] {
  if (project.folders && project.folders.length > 0) {
    const primary = project.folders.filter((f) => f.primary);
    return [...primary, ...project.folders.filter((f) => !f.primary)];
  }
  const locs = projectLocations(project);
  if (locs.length === 0 && !project.cwd) return [];
  return [
    {
      id: `pf-${project.id}`,
      name: basenameOfPath(project.cwd) || project.name,
      primary: true,
      paths: locs.map((l) => ({ targetId: l.targetId, path: l.path })),
    },
  ];
}

/** The machines a project lives on (its locations), home first. */
export function projectMachineIds(project: ProjectWithFolders): string[] {
  return projectLocations(project).map((l) => l.targetId);
}

export interface FolderMachineRow {
  targetId: string;
  /** Path on that machine, or undefined: "Not on <machine>". */
  path?: string;
}

/**
 * One line per machine of the project for a folder: its path there, or a missing marker. A folder
 * found on a machine the project isn't on (yet) still shows.
 */
export function folderMachineRows(folder: ProjectFolder, machineIds: readonly string[]): FolderMachineRow[] {
  const byTarget = new Map(folder.paths.map((p) => [p.targetId, p.path]));
  const rows: FolderMachineRow[] = machineIds.map((targetId) => ({ targetId, path: byTarget.get(targetId) }));
  for (const p of folder.paths) {
    if (!machineIds.includes(p.targetId)) rows.push({ targetId: p.targetId, path: p.path });
  }
  return rows;
}

/** Folders the project still has room for. */
export function foldersLeft(project: ProjectWithFolders, max = MAX_PROJECT_FOLDERS): number {
  return Math.max(0, max - projectFolders(project).length);
}

/** Extra (non-primary) folders of a project on one machine, for the thread footer. */
export function extraFoldersOnTarget(
  project: ProjectWithFolders | null | undefined,
  targetId: string | undefined,
): { name: string; path?: string }[] {
  if (!project || !targetId) return [];
  return projectFolders(project)
    .filter((f) => !f.primary)
    .map((f) => ({ name: f.name, path: f.paths.find((p) => p.targetId === targetId)?.path }));
}
