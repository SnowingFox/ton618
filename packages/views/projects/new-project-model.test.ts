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
  gitHubSourceHint,
  machinesHint,
  splitBrowseInput,
  targetForPickedProject,
  threadCreateCwd,
  userCloudReadinessForProject,
  validateGitUrl,
  type NewProjectStep,
} from "./new-project-model";
import { projectSources } from "./project-sources";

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
    let stack: NewProjectStep[] = [{ kind: "source" }, { kind: "from", source: "github" }, { kind: "create" }];
    stack = pushStep(stack, { kind: "machine", purpose: "location" });
    stack = pushStep(stack, { kind: "create" });
    expect(stack.map((s) => s.kind)).toEqual(["source", "from", "create"]);
  });

  test("popToCreate drops the steps opened from the Create sheet", () => {
    const stack: NewProjectStep[] = [
      { kind: "source" },
      { kind: "from", source: "github" },
      { kind: "create" },
      { kind: "machine", purpose: "location" },
    ];
    expect(popToCreate(stack).map((s) => s.kind)).toEqual(["source", "from", "create"]);
  });
});

describe("source rows", () => {
  test("hints are short: login · N repos, machine name or count", () => {
    expect(gitHubSourceHint({ kind: "ready", login: "acme", repoCount: 283 })).toBe("acme · 283 repos");
    expect(gitHubSourceHint({ kind: "ready", login: "acme", repoCount: 1 })).toBe("acme · 1 repo");
    expect(gitHubSourceHint({ kind: "ready", login: "acme" })).toBe("acme");
    expect((["loading", "connect", "install", "unavailable"] as const).map((kind) => gitHubSourceHint({ kind }))).toEqual([
      "", "Connect", "Add repositories", "Not set up",
    ]);
    expect([[], [{ name: "MacBook" }], [{ name: "a" }, { name: "b" }]].map(machinesHint)).toEqual(["No machine yet", "MacBook", "2 machines"]);
  });

  test("search filters by label", () => {
    const rows = projectSources.all();
    expect(rows.map((r) => r.label)).toEqual(["GitHub repository", "Folder on a machine", "Git URL", "Empty project"]);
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

  test("preserves chosen device unless positive repo readiness is established; host flags, expired or unverified tokens keep device (M5a)", () => {
    const NOW = Date.parse("2026-12-21T12:00:00Z");
    const privHttps = { targetId: "", cwd: "", repoUrl: "https://git.example.org/acme/private.git" };
    const sshProj = { targetId: "", cwd: "", repoUrl: "git@git.example.org:acme/private.git" };

    // Ordinary selection from both picker dropdown and quick-selection pill (no meta.cloudReady):
    const selectFromUI = (
      proj: typeof privHttps,
      tokens: Parameters<typeof userCloudReadinessForProject>[1],
      metaCloudReady?: boolean,
      current = { onCloud: false, targetId: "laptop-a" as string | null },
    ) => {
      const readiness = metaCloudReady ?? userCloudReadinessForProject(proj, tokens, NOW);
      return targetForPickedProject(proj, current, CLOUD, { cloudReady: readiness, fallbackDeviceId: "laptop-a" });
    };

    // 1. Absent token -> unknown -> keeps Laptop A.
    expect(userCloudReadinessForProject(privHttps, [], NOW)).toBeUndefined();
    expect(selectFromUI(privHttps, [])).toBeNull();

    // 2. Disabled (allowSandbox: false, non-expired) -> false -> keeps Laptop A and shows "Devices only".
    const disabledTok = [{ host: "git.example.org", allowSandbox: false, lastVerifiedAt: "2026-12-20T00:00:00Z" }];
    expect(userCloudReadinessForProject(privHttps, disabledTok, NOW)).toBe(false);
    expect(selectFromUI(privHttps, disabledTok)).toBeNull();
    expect(locationSummary(privHttps, () => undefined, { cloudReady: false })).toBe("Devices only");
    expect(selectFromUI(privHttps, disabledTok, undefined, { onCloud: true, targetId: null })).toBe("laptop-a");

    // 3. Expired token (even with allowSandbox: true) -> unknown -> keeps Laptop A.
    const expiredTok = [{ host: "git.example.org", allowSandbox: true, expiresAt: "2026-12-20T00:00:00Z", lastVerifiedAt: "2026-12-19T00:00:00Z" }];
    expect(userCloudReadinessForProject(privHttps, expiredTok, NOW)).toBeUndefined();
    expect(selectFromUI(privHttps, expiredTok)).toBeNull();

    // 4. Never-verified token with allowSandbox: true -> unknown -> keeps Laptop A.
    const unverifiedTok = [{ host: "git.example.org", allowSandbox: true }];
    expect(userCloudReadinessForProject(privHttps, unverifiedTok, NOW)).toBeUndefined();
    expect(selectFromUI(privHttps, unverifiedTok)).toBeNull();

    // 5. Previously verified host-level token with allowSandbox: true (no current repo probe) -> unknown -> keeps Laptop A.
    const verifiedHostTok = [{ host: "git.example.org", allowSandbox: true, lastVerifiedAt: "2026-12-20T00:00:00Z" }];
    expect(userCloudReadinessForProject(privHttps, verifiedHostTok, NOW)).toBeUndefined();
    expect(selectFromUI(privHttps, verifiedHostTok)).toBeNull();

    // 6. Explicit positive repo-level probe readiness (meta.cloudReady === true) -> switches to Cloud.
    expect(selectFromUI(privHttps, verifiedHostTok, true)).toBe(CLOUD);
    expect(targetForPickedProject(cloud, { onCloud: false, targetId: null }, CLOUD)).toBe(CLOUD);

    // 7. SSH project -> always false (device-only), keeps Laptop A and shows "Device (SSH)".
    expect(userCloudReadinessForProject(sshProj, verifiedHostTok, NOW)).toBe(false);
    expect(locationSummary(sshProj, () => undefined)).toBe("Device (SSH)");
    expect(selectFromUI(sshProj, verifiedHostTok)).toBeNull();

    // 8. Primary device project still switches to its primary machine; Cloud without fallback device stays null.
    expect(targetForPickedProject(repo, { onCloud: false, targetId: "tgt-c" }, CLOUD)).toBe("tgt-a");
    expect(targetForPickedProject(privHttps, { onCloud: true }, CLOUD, { cloudReady: false })).toBeNull();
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
