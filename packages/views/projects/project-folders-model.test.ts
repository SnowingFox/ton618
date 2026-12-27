import { describe, expect, test } from "bun:test";
import type { ProjectFolder } from "@ton618/core";
import {
  MAX_PROJECT_FOLDERS,
  addPicks,
  extraFoldersOnTarget,
  folderMachineRows,
  foldersLeft,
  isSelectableGitFolder,
  makePrimaryPick,
  nestedPicks,
  pickCounter,
  projectFolders,
  projectNameForPicks,
  resolveFolderSelection,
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

describe("what confirming the folder picker selects", () => {
  const select = (more: Partial<Parameters<typeof resolveFolderSelection>[0]>) => resolveFolderSelection({ picks: [], filter: "", browsedDir: "~/dev/", ...more });

  test("the ticked folders, else the row that was typed for, else the open folder", () => {
    const activeRow = { path: "/Users/alice/dev/notes" };
    expect(select({ picks: ["~/dev/web", "~/dev/api"], filter: "notes", activeRow })).toEqual({ paths: ["~/dev/web", "~/dev/api"], labelTarget: "~/dev/web" });
    expect(select({ filter: "notes", activeRow })?.paths).toEqual(["/Users/alice/dev/notes"]);
    expect(select({ activeRow })?.paths).toEqual(["~/dev"]);
    expect(select({ filter: "x", activeRow: "up" })?.paths).toEqual(["~/dev"]);
  });

  test("nothing that the project has already", () => {
    expect(select({ isTaken: (path) => path === "~/dev" })).toBeNull();
  });
});
