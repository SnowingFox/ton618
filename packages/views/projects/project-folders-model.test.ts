import { describe, expect, test } from "bun:test";
import type { ProjectFolder } from "@ton618/core";
import {
  MAX_PROJECT_FOLDERS,
  addPicks,
  extraFoldersOnTarget,
  findDirEntryByPath,
  folderMachineRows,
  foldersLeft,
  isSelectableGitFolder,
  makePrimaryPick,
  nestedPicks,
  pickCounter,
  projectFolders,
  projectNameForPicks,
  resolveGitOnlyFolderSelection,
  togglePick,
} from "./project-folders-model";

describe("folder picks (TON-194)", () => {
  test("selection order, untick, and the limit", () => {
    let picks: string[] = [];
    for (const p of ["~/web", "~/api", "~/docs"]) {
      const r = togglePick(picks, p);
      expect(r.kind).toBe("added");
      picks = r.picks;
    }
    expect(picks).toEqual(["~/web", "~/api", "~/docs"]);
    expect(projectNameForPicks(picks)).toBe("web");
    // The same folder twice (trailing slash, ~ vs absolute) unticks it.
    expect(togglePick(picks, "~/api/").picks).toEqual(["~/web", "~/docs"]);
    expect(togglePick(picks, "/Users/me/api", MAX_PROJECT_FOLDERS, "/Users/me").picks).toEqual(["~/web", "~/docs"]);

    const ten = Array.from({ length: 10 }, (_, i) => `~/f${i}`);
    const r = togglePick(ten, "~/f10");
    expect(r.kind).toBe("limit");
    expect(r.picks).toHaveLength(10);
    expect(togglePick(ten, "~/f3").kind).toBe("removed");
    expect(pickCounter(3)).toBe("3 selected · max 10");
  });

  test("native dialog adds in order, skips duplicates, caps at 10", () => {
    const { picks, skipped } = addPicks(["/a/web"], ["/a/api", "/a/web/", ...Array.from({ length: 12 }, (_, i) => `/a/x${i}`)]);
    expect(picks).toHaveLength(10);
    expect(picks.slice(0, 3)).toEqual(["/a/web", "/a/api", "/a/x0"]);
    expect(skipped).toBe(4);
  });

  test("make primary and nested warnings", () => {
    expect(makePrimaryPick(["~/web", "~/api", "~/docs"], "~/docs")).toEqual(["~/docs", "~/web", "~/api"]);
    expect(makePrimaryPick(["~/web"], "~/web")).toEqual(["~/web"]);
    const nested = nestedPicks(["~/dev", "~/dev/web", "~/api"]);
    expect(nested.get("~/dev")).toBe("web");
    expect(nested.get("~/dev/web")).toBe("dev");
    expect(nested.has("~/api")).toBe(false);
    expect(nestedPicks(["~/dev", "~/devtools"]).size).toBe(0);
  });
});

describe("Folders card (TON-194)", () => {
  const base = { id: "p", name: "Stack", targetId: "mac", cwd: "~/dev/web", repoUrl: "" };

  test("an older server's project stands in as one primary folder", () => {
    const folders = projectFolders({ ...base, locations: [{ targetId: "mac", path: "~/dev/web", primary: true }] });
    expect(folders).toEqual([{ id: "pf-p", name: "web", primary: true, paths: [{ targetId: "mac", path: "~/dev/web" }] }]);
    expect(foldersLeft({ ...base })).toBe(9);
  });

  test("per-machine rows show Not on <machine>", () => {
    const api: ProjectFolder = { id: "f2", name: "api", primary: false, paths: [{ targetId: "mac", path: "~/dev/api" }] };
    const web: ProjectFolder = { id: "f1", name: "web", primary: true, paths: [{ targetId: "mac", path: "~/dev/web" }, { targetId: "linux", path: "/home/me/web" }] };
    const project = { ...base, folders: [api, web], locations: [{ targetId: "mac", path: "~/dev/web", primary: true }, { targetId: "linux", path: "/home/me/web", primary: false }] };
    expect(projectFolders(project).map((f) => f.name)).toEqual(["web", "api"]);
    expect(folderMachineRows(api, ["mac", "linux"])).toEqual([
      { targetId: "mac", path: "~/dev/api" },
      { targetId: "linux", path: undefined },
    ]);
    expect(extraFoldersOnTarget(project, "linux")).toEqual([{ name: "api", path: undefined }]);
    expect(extraFoldersOnTarget(project, "mac")).toEqual([{ name: "api", path: "~/dev/api" }]);
  });
});

describe("Git-only machine folder selection (TON-323)", () => {
  test("only entries with isGitRepo === true are selectable", () => {
    expect(isSelectableGitFolder({ isGitRepo: true })).toBe(true);
    expect(isSelectableGitFolder({ isGitRepo: false })).toBe(false);
    expect(isSelectableGitFolder({})).toBe(false);
    expect(isSelectableGitFolder(undefined)).toBe(false);
  });

  test("findDirEntryByPath normalizes ~ and absolute home paths", () => {
    const entries = [
      { path: "/Users/alice/dev/web", isGitRepo: true },
      { path: "/Users/alice/dev/notes", isGitRepo: false },
    ];
    expect(findDirEntryByPath(entries, "~/dev/web/", "/Users/alice")?.isGitRepo).toBe(true);
    expect(findDirEntryByPath(entries, "~/dev/notes", "/Users/alice")?.isGitRepo).toBe(false);
    expect(findDirEntryByPath(entries, "~/dev/missing", "/Users/alice")).toBeUndefined();
  });

  test("blocks confirming non-git browsed folders and non-git filtered rows while allowing git repos", () => {
    // Browsing ~/dev (not a git repo) with nothing ticked: selection disallowed.
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "",
        browsedDir: "~/dev/",
        browsedIsGitRepo: false,
      }),
    ).toBeNull();

    // Filtering onto a non-git row: selection disallowed (user must open to drill down).
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "notes",
        activeRow: { path: "/Users/alice/dev/notes", isGitRepo: false },
        browsedDir: "~/dev/",
        browsedIsGitRepo: false,
      }),
    ).toBeNull();

    // Filtering onto a verified git repo row: allowed.
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "web",
        activeRow: { path: "/Users/alice/dev/web", isGitRepo: true },
        browsedDir: "~/dev/",
        browsedIsGitRepo: false,
      }),
    ).toEqual({ paths: ["/Users/alice/dev/web"], labelTarget: "/Users/alice/dev/web" });

    // Inside a verified git repo directory: allowed.
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "",
        browsedDir: "~/dev/web/",
        browsedIsGitRepo: true,
      }),
    ).toEqual({ paths: ["~/dev/web"], labelTarget: "~/dev/web" });

    // Already-taken git repo directory: disallowed.
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "",
        browsedDir: "~/dev/web/",
        browsedIsGitRepo: true,
        isTaken: (p) => p === "~/dev/web",
      }),
    ).toBeNull();

    // Explicit ticked git picks always take precedence.
    expect(
      resolveGitOnlyFolderSelection({
        picks: ["~/dev/web", "~/dev/api"],
        filter: "",
        browsedDir: "~/dev/",
        browsedIsGitRepo: false,
      }),
    ).toEqual({ paths: ["~/dev/web", "~/dev/api"], labelTarget: "~/dev/web" });

    // M7: Legacy locate/repair mode (gitOnly: false) allows relocating an existing plain folder,
    // while new project creation (gitOnly: true) rejects the exact same path.
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "",
        browsedDir: "~/dev/legacy-plain/",
        browsedIsGitRepo: false,
        gitOnly: false,
      }),
    ).toEqual({ paths: ["~/dev/legacy-plain"], labelTarget: "~/dev/legacy-plain" });
    expect(
      resolveGitOnlyFolderSelection({
        picks: [],
        filter: "",
        browsedDir: "~/dev/legacy-plain/",
        browsedIsGitRepo: false,
        gitOnly: true,
      }),
    ).toBeNull();
  });
});
