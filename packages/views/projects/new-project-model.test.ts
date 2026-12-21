import { describe, expect, test } from "bun:test";
import {
  asDir,
  canonicalGitOrigin,
  emptyProjectDir,
  filterByLabel,
  filterFolders,
  filterProjects,
  gitUrlValidationError,
  homeFromEntries,
  locationOnTarget,
  locationSummary,
  machineSubtitleForProject,
  parentDir,
  popStep,
  popToCreate,
  projectCwdOnTarget,
  projectLocations,
  projectSourceLabel,
  pushStep,
  repoNameFromUrl,
  repoOwnerFromUrl,
  shortRemote,
  sourceRows,
  splitBrowseInput,
  targetForPickedProject,
  threadCreateCwd,
  userCloudReadinessForProject,
  validateGitUrl,
  type NewProjectStep,
} from "./new-project-model";

const CLOUD = "__cloud_auto__";

describe("step stack", () => {
  test("push, Esc back, Esc on the first step closes", () => {
    let stack: NewProjectStep[] = [{ kind: "source" }];
    stack = pushStep(stack, { kind: "machine", purpose: "folder" });
    stack = pushStep(stack, { kind: "folder", targetId: "tgt-a" });
    expect(stack.map((s) => s.kind)).toEqual(["source", "machine", "folder"]);
    stack = popStep(stack)!;
    expect(stack.map((s) => s.kind)).toEqual(["source", "machine"]);
    stack = popStep(stack)!;
    expect(popStep(stack)).toBeNull();
  });

  test("re-opening a step already on the stack returns to it", () => {
    let stack: NewProjectStep[] = [{ kind: "source" }, { kind: "github" }, { kind: "create" }];
    stack = pushStep(stack, { kind: "machine", purpose: "location" });
    stack = pushStep(stack, { kind: "create" });
    expect(stack.map((s) => s.kind)).toEqual(["source", "github", "create"]);
  });

  test("popToCreate drops the steps opened from the Create sheet", () => {
    const stack: NewProjectStep[] = [
      { kind: "source" },
      { kind: "github" },
      { kind: "create" },
      { kind: "machine", purpose: "location" },
    ];
    expect(popToCreate(stack).map((s) => s.kind)).toEqual(["source", "github", "create"]);
  });
});

describe("source rows", () => {
  test("hints are short: login · N repos, machine name or count", () => {
    const rows = sourceRows({
      github: { kind: "ready", login: "acme", repoCount: 283 },
      machines: [{ name: "MacBook", status: "online" }],
    });
    expect(rows.map((r) => r.label)).toEqual(["GitHub repository", "Folder on a machine", "Git URL", "Empty project"]);
    expect(rows[0]!.hint).toBe("acme · 283 repos");
    expect(rows[1]!.hint).toBe("MacBook");
    expect(
      sourceRows({
        github: { kind: "connect" },
        machines: [
          { name: "a", status: "online" },
          { name: "b", status: "offline" },
        ],
      }).map((r) => r.hint),
    ).toEqual(["Connect", "2 machines", "Any Git repository", "No repository yet"]);
  });

  test("search filters by label", () => {
    const rows = sourceRows({ github: { kind: "loading" }, machines: [] });
    expect(filterByLabel(rows, "git").map((r) => r.id)).toEqual(["github", "git-url"]);
    expect(filterByLabel(rows, "").length).toBe(4);
  });
});

describe("git URLs", () => {
  test("accepts https, ssh and scp-style URLs; rejects userinfo, http, queries, fragments, and the rest (M4)", () => {
    expect(validateGitUrl(" https://github.com/acme/web.git ")).toBe("https://github.com/acme/web.git");
    expect(validateGitUrl("git@gitlab.com:group/sub/app.git")).toBe("git@gitlab.com:group/sub/app.git");
    expect(validateGitUrl("ssh://git@host.example:2222/acme/web")).toBe("ssh://git@host.example:2222/acme/web");
    expect(validateGitUrl("http://git.example.org/acme/web.git")).toBeNull();
    expect(validateGitUrl("https://user:secret@git.example.org/acme/web.git")).toBeNull();
    expect(validateGitUrl("https://git.example.org/acme/web.git?token=abc")).toBeNull();
    expect(validateGitUrl("https://git.example.org/acme/web.git#main")).toBeNull();
    expect(validateGitUrl("acme/web")).toBeNull();
    expect(validateGitUrl("not a url")).toBeNull();
    expect(validateGitUrl("")).toBeNull();
    expect(gitUrlValidationError("https://user:secret@git.example.org/acme/web.git")).toContain("embedded credentials");
    expect(gitUrlValidationError("http://git.example.org/acme/web.git")).toContain("Plain http://");
    expect(gitUrlValidationError("https://git.example.org/acme/web.git?foo=1")).toContain("query");
  });

  test("canonicalGitOrigin binds scheme, host, and non-default port for credential draft isolation (H2)", () => {
    expect(canonicalGitOrigin("https://git.example.org/acme/a.git")).toBe("https://git.example.org");
    expect(canonicalGitOrigin("https://git.example.org:443/acme/b.git")).toBe("https://git.example.org");
    expect(canonicalGitOrigin("https://git.example.org:8443/acme/b.git")).toBe("https://git.example.org:8443");
    expect(canonicalGitOrigin("git@git.example.org:acme/a.git")).toBe("scp://git.example.org");
    expect(canonicalGitOrigin("ssh://git@git.example.org:2222/acme/a.git")).toBe("ssh://git.example.org:2222");
  });

  test("name and owner come from the path", () => {
    expect(repoNameFromUrl("https://github.com/acme/web.git")).toBe("web");
    expect(repoOwnerFromUrl("https://github.com/acme/web.git")).toBe("acme");
    expect(repoNameFromUrl("git@gitlab.com:group/sub/app.git")).toBe("app");
    expect(repoOwnerFromUrl("git@gitlab.com:group/sub/app.git")).toBe("sub");
  });

  test("remotes shorten to owner/repo on GitHub, host/path elsewhere, never credentials", () => {
    expect(shortRemote("git@github.com:a/b.git")).toBe("a/b");
    expect(shortRemote("https://github.com/a/b.git")).toBe("a/b");
    expect(shortRemote("https://user:tok@github.com/a/b")).toBe("a/b");
    expect(shortRemote("https://gitlab.example.com/g/x.git")).toBe("gitlab.example.com/g/x");
    expect(shortRemote(undefined)).toBe("");
  });

  test("project source label", () => {
    expect(projectSourceLabel({ repoUrl: "https://github.com/acme/web.git" })).toEqual({ kind: "github", text: "acme/web" });
    expect(projectSourceLabel({ repoUrl: "git@gitlab.com:g/x.git" })).toEqual({ kind: "gitlab", text: "gitlab.com/g/x" });
    expect(projectSourceLabel({ repoUrl: "https://code.example.org/team/sub/app.git" })).toEqual({ kind: "git", text: "code.example.org/team/sub/app" });
    expect(projectSourceLabel({ repoUrl: "" })).toEqual({ kind: "folder", text: "Folder" });
  });
});

describe("folder browser paths", () => {
  test("splitBrowseInput separates the listed folder from the typed filter", () => {
    expect(splitBrowseInput("~/")).toEqual({ dir: "~/", filter: "" });
    expect(splitBrowseInput("~")).toEqual({ dir: "~/", filter: "" });
    expect(splitBrowseInput("~/de")).toEqual({ dir: "~/", filter: "de" });
    expect(splitBrowseInput("/Users/me/dev/ton")).toEqual({ dir: "/Users/me/dev/", filter: "ton" });
    expect(splitBrowseInput("web")).toEqual({ dir: "~/", filter: "web" });
  });

  test("parentDir walks up, through home when known", () => {
    expect(parentDir("/a/b/")).toBe("/a/");
    expect(parentDir("/a/")).toBe("/");
    expect(parentDir("/")).toBeNull();
    expect(parentDir("~/")).toBeNull();
    expect(parentDir("~/", "/Users/me")).toBe("/Users/");
    expect(parentDir("~/dev/", "/Users/me")).toBe("/Users/me/");
    expect(parentDir("~/dev/")).toBe("~/");
  });

  test("homeFromEntries reads the parent of a listed home entry", () => {
    expect(homeFromEntries([{ path: "/Users/me/dev" }])).toBe("/Users/me");
    expect(homeFromEntries([])).toBeUndefined();
  });

  test("filterFolders: prefix matches first", () => {
    const names = filterFolders([{ name: "my-dev" }, { name: "dev" }, { name: "Desktop" }], "de").map((e) => e.name);
    expect(names).toEqual(["dev", "Desktop", "my-dev"]);
    expect(asDir("~")).toBe("~/");
    expect(asDir("/x")).toBe("/x/");
  });

  test("empty project folder is a slug under the workbench", () => {
    expect(emptyProjectDir("My Notes!")).toBe("~/.ton618/workbench/my-notes");
    expect(emptyProjectDir("  ")).toBe("~/.ton618/workbench/project");
  });
});

const folder = { targetId: "tgt-a", cwd: "/Users/me/dev/web", repoUrl: "" };
const repo = {
  targetId: "tgt-a",
  cwd: "/Users/me/dev/web",
  repoUrl: "https://github.com/acme/web.git",
  locations: [
    { targetId: "tgt-b", path: "~/.ton618/workbench/acme/web", primary: false },
    { targetId: "tgt-a", path: "/Users/me/dev/web", primary: true },
  ],
};
const cloud = { targetId: "", cwd: "", repoUrl: "https://github.com/acme/api.git" };

describe("project locations", () => {
  test("server locations come primary first; older servers fall back to target + cwd", () => {
    expect(projectLocations(repo).map((l) => l.targetId)).toEqual(["tgt-a", "tgt-b"]);
    expect(projectLocations(folder)).toEqual([{ targetId: "tgt-a", path: "/Users/me/dev/web", primary: true }]);
    expect(projectLocations(cloud)).toEqual([]);
    expect(locationOnTarget(repo, "tgt-b")?.path).toBe("~/.ton618/workbench/acme/web");
    expect(projectCwdOnTarget(repo, "tgt-c")).toBe("");
  });

  test("summary: one machine · path, N machines, Cloud", () => {
    const names = (id: string) => ({ "tgt-a": "MacBook", "tgt-b": "Studio" })[id];
    expect(locationSummary(folder, names)).toBe("MacBook · ~/dev/web");
    expect(locationSummary(repo, names)).toBe("2 machines");
    expect(locationSummary(cloud, names)).toBe("Cloud");
    expect(locationSummary({ ...cloud, locations: [{ targetId: "tgt-b", path: "~/x", primary: false }] }, names)).toBe(
      "Cloud · 1 machine",
    );
  });
});

describe("composer project ↔ machine", () => {
  test("keeps the machine when the project lives there, or the run is on cloud", () => {
    expect(targetForPickedProject(repo, { onCloud: false, targetId: "tgt-b" }, CLOUD)).toBeNull();
    expect(targetForPickedProject(repo, { onCloud: true }, CLOUD)).toBeNull();
  });

  test("a folder project leaves Cloud for its machine (a folder only lives on its machines)", () => {
    expect(targetForPickedProject(folder, { onCloud: true }, CLOUD)).toBe("tgt-a");
  });

  test("preserves chosen device when targetless HTTPS readiness is unknown or device-only; switches only when verified or without a device (M5)", () => {
    expect(targetForPickedProject(repo, { onCloud: false, targetId: "tgt-c" }, CLOUD)).toBe("tgt-a");
    // Ordinary reselection of a targetless HTTPS project with unknown readiness keeps user's chosen device!
    expect(targetForPickedProject(cloud, { onCloud: false, targetId: "tgt-c" }, CLOUD)).toBeNull();
    // Explicitly verified Cloud readiness or no device selected picks Cloud.
    expect(targetForPickedProject(cloud, { onCloud: false, targetId: "tgt-c" }, CLOUD, { cloudReady: true })).toBe(CLOUD);
    expect(targetForPickedProject(cloud, { onCloud: false, targetId: null }, CLOUD)).toBe(CLOUD);
    // M5: targetless SSH project and device-only HTTPS project (cloudReady: false) NEVER switch a selected device to Cloud.
    const sshProj = { targetId: "", cwd: "", repoUrl: "git@git.example.org:acme/private.git" };
    const privHttps = { targetId: "", cwd: "", repoUrl: "https://git.example.org/acme/private.git" };
    expect(locationSummary(sshProj, () => undefined)).toBe("Device (SSH)");
    expect(locationSummary(privHttps, () => undefined, { cloudReady: false })).toBe("Devices only");
    expect(targetForPickedProject(sshProj, { onCloud: false, targetId: "tgt-c" }, CLOUD)).toBeNull();
    expect(targetForPickedProject(privHttps, { onCloud: false, targetId: "tgt-c" }, CLOUD, { cloudReady: false })).toBeNull();
    // On Cloud, selecting a device-only project switches to a fallback device when available, or returns null (no-device case).
    expect(targetForPickedProject(privHttps, { onCloud: true }, CLOUD, { cloudReady: false, fallbackDeviceId: "tgt-mac" })).toBe("tgt-mac");
    expect(targetForPickedProject(privHttps, { onCloud: true }, CLOUD, { cloudReady: false })).toBeNull();
    // Per-user readiness reads ONLY the current user's own saved host tokens (never shared project state).
    expect(userCloudReadinessForProject(privHttps, [{ host: "git.example.org", allowSandbox: false }])).toBe(false);
    expect(userCloudReadinessForProject(privHttps, [{ host: "git.example.org", allowSandbox: true }])).toBe(true);
    expect(userCloudReadinessForProject(privHttps, [])).toBeUndefined();
    expect(userCloudReadinessForProject(sshProj, [{ host: "git.example.org", allowSandbox: true }])).toBe(false);
  });

  test("thread cwd: a repo project off its primary sends none; folders send their path", () => {
    expect(threadCreateCwd(repo, "tgt-b", "~/.ton618/workbench/acme/web")).toBeUndefined();
    expect(threadCreateCwd(repo, "tgt-a", "/Users/me/dev/web")).toBe("/Users/me/dev/web");
    expect(threadCreateCwd(folder, "tgt-b", "/srv/web")).toBe("/srv/web");
    expect(threadCreateCwd(null, "tgt-a", "")).toBeUndefined();
  });

  test("machine menu subtitle: the path where it lives, else Clones on first run for repos", () => {
    expect(machineSubtitleForProject(repo, "tgt-b")).toBe("~/.ton618/workbench/acme/web");
    expect(machineSubtitleForProject(repo, "tgt-a")).toBe("~/dev/web");
    expect(machineSubtitleForProject(repo, "tgt-c")).toBe("Clones on first run");
    expect(machineSubtitleForProject(folder, "tgt-c")).toBeNull();
    expect(machineSubtitleForProject(null, "tgt-a")).toBeNull();
  });

  test("project search matches names first, then repo or path", () => {
    const list = [
      { name: "api", cwd: "/srv/web-api", repoUrl: "" },
      { name: "web", cwd: "/x", repoUrl: "" },
    ];
    expect(filterProjects(list, "web").map((p) => p.name)).toEqual(["web", "api"]);
  });
});
