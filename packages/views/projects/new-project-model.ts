import type { ExecutionTarget, Project } from "@ton618/core";
import { compactPath } from "../common/format";

/*
 * Pure logic of the New project flow and the per-machine project locations (TON-161). The
 * dialog (new-project-dialog.tsx), the Projects page and the composer pickers render from these.
 */

/* -------------------------------------------------------------------------- */
/* Steps                                                                       */
/* -------------------------------------------------------------------------- */

export type NewProjectSource = "github" | "folder" | "git-url" | "empty";

/** Why the machine chooser is open: what picking a machine leads to. */
export type MachinePurpose =
  /** Folder on a machine: next is the folder browser. */
  | "folder"
  /** Git URL / Empty project: next is the Create sheet. */
  | "git-url"
  | "empty"
  /** Change where a GitHub project lives (Cloud or a machine), back to the Create sheet. */
  | "location"
  /** Add one more machine to an existing project. */
  | "add-location";

export type NewProjectStep =
  | { kind: "source" }
  | { kind: "github" }
  | { kind: "git-url" }
  | { kind: "machine"; purpose: MachinePurpose }
  | { kind: "folder"; targetId: string; addLocation?: boolean }
  | { kind: "clone-to"; targetId: string }
  | { kind: "branch" }
  | { kind: "create" };

export function stepKey(step: NewProjectStep): string {
  switch (step.kind) {
    case "machine":
      return `machine:${step.purpose}`;
    case "folder":
      return `folder:${step.targetId}${step.addLocation ? ":add" : ""}`;
    case "clone-to":
      return `clone-to:${step.targetId}`;
    default:
      return step.kind;
  }
}

/** Opening a step pushes it; Esc pops. Re-opening a step already on the stack returns to it. */
export function pushStep(stack: readonly NewProjectStep[], step: NewProjectStep): NewProjectStep[] {
  const key = stepKey(step);
  const existing = stack.findIndex((s) => stepKey(s) === key);
  if (existing >= 0) return [...stack.slice(0, existing), step];
  return [...stack, step];
}

/** Esc: one step back; null at the first step (close the dialog). */
export function popStep(stack: readonly NewProjectStep[]): NewProjectStep[] | null {
  if (stack.length <= 1) return null;
  return stack.slice(0, -1);
}

/** Back to the Create sheet if it is on the stack (after changing the location or branch). */
export function popToCreate(stack: readonly NewProjectStep[]): NewProjectStep[] {
  const idx = stack.findIndex((s) => s.kind === "create");
  return idx >= 0 ? stack.slice(0, idx + 1) : [...stack];
}

/* -------------------------------------------------------------------------- */
/* Source rows                                                                 */
/* -------------------------------------------------------------------------- */

export interface SourceHintInput {
  github:
    | { kind: "loading" }
    | { kind: "unavailable" }
    | { kind: "connect" }
    | { kind: "install"; login?: string }
    | { kind: "ready"; login?: string; repoCount?: number };
  machines: readonly Pick<ExecutionTarget, "name" | "status">[];
}

export interface SourceRow {
  id: NewProjectSource;
  label: string;
  hint: string;
}

export function sourceRows(input: SourceHintInput): SourceRow[] {
  const g = input.github;
  const githubHint =
    g.kind === "ready"
      ? [g.login, g.repoCount !== undefined ? `${g.repoCount} ${g.repoCount === 1 ? "repo" : "repos"}` : ""]
          .filter(Boolean)
          .join(" · ")
      : g.kind === "connect"
        ? "Connect"
        : g.kind === "install"
          ? "Add repositories"
          : g.kind === "unavailable"
            ? "Not set up"
            : "";
  const machines = input.machines;
  const machineHint =
    machines.length === 0
      ? "No machine yet"
      : machines.length === 1
        ? machines[0]!.name
        : `${machines.length} machines`;
  return [
    { id: "github", label: "GitHub repository", hint: githubHint },
    { id: "folder", label: "Folder on a machine", hint: machineHint },
    { id: "git-url", label: "Git URL", hint: "Any Git repository" },
    { id: "empty", label: "Empty project", hint: "No repository yet" },
  ];
}

export function filterByLabel<T extends { label: string }>(rows: readonly T[], query: string): T[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...rows];
  return rows.filter((r) => r.label.toLowerCase().includes(q));
}

/* -------------------------------------------------------------------------- */
/* Git URLs                                                                    */
/* -------------------------------------------------------------------------- */

const HTTPS_GIT_STRICT = /^https:\/\/([^/@\s:?#]+(?::\d+)?)\/([^\s?#]+?)\/?$/i;
const HTTPS_GIT_DISPLAY = /^https?:\/\/(?:[^/@\s]+@)?([^/\s:?#]+(?::\d+)?)\/([^\s?#]+?)\/?$/i;
const SSH_SCHEME_GIT = /^ssh:\/\/(?:([^@/\s:]+)@)?([^/\s:?#]+)(?::(\d+))?\/([^\s?#]+?)\/?$/i;
const SCP_GIT = /^(?:[\w.-]+@)?([\w.-]+):([^\s?#]+?)\/?$/;
const SCP_GIT_STRICT = /^[\w.-]+@([\w.-]+):([^\s?#]+?)\/?$/;

interface ParsedGitUrl {
  scheme: "https" | "ssh" | "scp";
  host: string;
  /** Non-default port when present (omitted for https:443). */
  port?: string;
  /** Repository path without a leading slash or trailing .git: "owner/repo" or "group/sub/repo". */
  path: string;
}

function hasControlOrUnsafe(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const code = s.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return /[\\\s]/.test(s) || s.startsWith("-") || /^[a-z][a-z0-9+.-]*::/i.test(s);
}

function parseGitUrlStrict(raw: string): ParsedGitUrl | null {
  const text = raw.trim();
  if (!text || hasControlOrUnsafe(text) || /[?#]/.test(text)) return null;

  const httpsMatch = HTTPS_GIT_STRICT.exec(text);
  if (httpsMatch) {
    const rawHost = httpsMatch[1]!.toLowerCase();
    const [hostname, port] = rawHost.includes(":") ? rawHost.split(":", 2) : [rawHost, ""];
    if (!hostname) return null;
    if (port) {
      const p = Number(port);
      if (!Number.isInteger(p) || p < 1 || p > 65535) return null;
    }
    const path = httpsMatch[2]!.replace(/^\/+/, "").replace(/\.git$/i, "");
    if (!path || path.includes("..")) return null;
    const normPort = port && port !== "443" ? port : undefined;
    return {
      scheme: "https",
      host: normPort ? `${hostname}:${normPort}` : hostname,
      port: normPort,
      path,
    };
  }

  const sshMatch = SSH_SCHEME_GIT.exec(text);
  if (sshMatch) {
    const hostname = sshMatch[2]!.toLowerCase();
    const port = sshMatch[3] || undefined;
    if (port) {
      const p = Number(port);
      if (!Number.isInteger(p) || p < 1 || p > 65535) return null;
    }
    const path = sshMatch[4]!.replace(/^\/+/, "").replace(/\.git$/i, "");
    if (!path || path.includes("..")) return null;
    return { scheme: "ssh", host: hostname, port, path };
  }

  const scpMatch = SCP_GIT_STRICT.exec(text);
  if (scpMatch) {
    const hostname = scpMatch[1]!.toLowerCase();
    const path = scpMatch[2]!.replace(/^\/+/, "").replace(/\.git$/i, "");
    if (!path || path.includes("..")) return null;
    return { scheme: "scp", host: hostname, path };
  }

  return null;
}

/** Lenient parser for display-only shortening of legacy stored remotes (strips any userinfo). */
function parseGitUrlForDisplay(raw: string): { host: string; path: string } | null {
  const strict = parseGitUrlStrict(raw);
  if (strict) return { host: strict.host, path: strict.path };
  const text = raw.trim();
  if (!text || /\s/.test(text)) return null;
  for (const re of [HTTPS_GIT_DISPLAY, SCP_GIT]) {
    const m = re.exec(text);
    if (!m) continue;
    const host = m[1]!.toLowerCase();
    const path = m[2]!.replace(/^\/+/, "").replace(/\.git$/i, "");
    if (path) return { host, path };
  }
  return null;
}

/**
 * A clone URL we accept for new project creation and probing: https://… (without credentials,
 * query, or fragment), ssh://… (without password), or git@host:path. Returns trimmed URL or null.
 */
export function validateGitUrl(raw: string): string | null {
  return parseGitUrlStrict(raw) ? raw.trim() : null;
}

/** Explain locally why a typed Git URL was rejected before any network probe runs (M4). */
export function gitUrlValidationError(raw: string): string | null {
  const text = raw.trim();
  if (!text) return null;
  if (validateGitUrl(text)) return null;
  if (/^http:\/\//i.test(text)) {
    return "Plain http:// URLs are not supported — use https://, ssh://, or git@host:owner/repo.";
  }
  if (/^https?:\/\/[^/\s]*@/i.test(text) || /^ssh:\/\/[^/\s]*:[^/\s]*@/i.test(text)) {
    return "Remove embedded credentials from the URL — configure tokens securely below instead.";
  }
  if (/[?#]/.test(text)) {
    return "Remove query parameters or fragments from the repository URL.";
  }
  return "That doesn’t look like a valid https://, ssh://, or git@host:owner/repo URL.";
}

/**
 * Canonical origin (`scheme://host[:port]`) for scoping credential drafts and probe results (H2).
 * Always includes any non-default port so switching `host:443` ↔ `host:8443` clears draft secrets.
 */
export function canonicalGitOrigin(raw: string | undefined): string | null {
  if (!raw) return null;
  const parsed = parseGitUrlStrict(raw);
  if (!parsed) return null;
  if (parsed.scheme === "https") {
    return `https://${parsed.host}`;
  }
  if (parsed.scheme === "ssh") {
    return parsed.port && parsed.port !== "22"
      ? `ssh://${parsed.host}:${parsed.port}`
      : `ssh://${parsed.host}`;
  }
  return `scp://${parsed.host}`;
}

/** Repository name from a clone URL ("…/acme/web.git" → "web"). */
export function repoNameFromUrl(raw: string): string {
  const parsed = parseGitUrlForDisplay(raw);
  if (!parsed) return "";
  return parsed.path.split("/").filter(Boolean).pop() ?? "";
}

/** Owner (first path segment) of a clone URL, "" for a single-segment path. */
export function repoOwnerFromUrl(raw: string): string {
  const parsed = parseGitUrlForDisplay(raw);
  if (!parsed) return "";
  const parts = parsed.path.split("/").filter(Boolean);
  return parts.length > 1 ? parts[parts.length - 2]! : "";
}

/**
 * A remote shown in one short muted word: GitHub remotes as "owner/repo", other hosts as
 * "host/owner/repo". Credentials never show.
 */
export function shortRemote(raw: string | undefined): string {
  if (!raw) return "";
  const parsed = parseGitUrlForDisplay(raw);
  if (!parsed) return raw.replace(/^[a-z]+:\/\/[^@/]*@/i, "").replace(/\.git$/i, "");
  return parsed.host === "github.com" ? parsed.path : `${parsed.host}/${parsed.path}`;
}

/** Detect the hosting family from a parsed Git URL host (matches server githost.DetectHostKind). */
export function detectGitHostFromUrl(raw: string | undefined): {
  kind: "github" | "gitlab" | "git";
  host: string;
  path: string;
} | null {
  if (!raw) return null;
  const parsed = parseGitUrlForDisplay(raw);
  if (!parsed) return null;
  const hostNoPort = parsed.host.replace(/:\d+$/, "");
  if (hostNoPort === "github.com" || hostNoPort === "www.github.com") {
    return { kind: "github", host: parsed.host === "www.github.com" ? "github.com" : parsed.host, path: parsed.path };
  }
  if (
    hostNoPort === "gitlab.com" ||
    hostNoPort === "www.gitlab.com" ||
    hostNoPort.startsWith("gitlab.") ||
    hostNoPort.startsWith("gitlab-") ||
    hostNoPort.includes(".gitlab.") ||
    hostNoPort.includes(".gitlab-")
  ) {
    return { kind: "gitlab", host: parsed.host, path: parsed.path };
  }
  return { kind: "git", host: parsed.host, path: parsed.path };
}

/** "GitHub", "GitLab" or the host, for a project's source label. */
export function projectSourceLabel(project: Pick<Project, "repoUrl">): { kind: "github" | "gitlab" | "git" | "folder"; text: string } {
  const url = project.repoUrl?.trim();
  if (!url) return { kind: "folder", text: "Folder" };
  const detected = detectGitHostFromUrl(url);
  if (detected?.kind === "github") return { kind: "github", text: detected.path };
  if (detected?.kind === "gitlab") return { kind: "gitlab", text: shortRemote(url) };
  return { kind: "git", text: shortRemote(url) };
}

/* -------------------------------------------------------------------------- */
/* Folder browser path math                                                    */
/* -------------------------------------------------------------------------- */

/** Ensures one trailing slash ("~" → "~/"; "/" stays "/"). */
export function asDir(path: string): string {
  const p = path.trim();
  if (!p) return "~/";
  return p.endsWith("/") ? p : `${p}/`;
}

/**
 * Splits the browser input into the folder being listed and the name filter typed after the
 * last slash: "/Users/me/de" → { dir: "/Users/me/", filter: "de" }.
 */
export function splitBrowseInput(input: string): { dir: string; filter: string } {
  const text = input.trim();
  if (!text) return { dir: "~/", filter: "" };
  if (text === "~") return { dir: "~/", filter: "" };
  const idx = text.lastIndexOf("/");
  if (idx < 0) return { dir: "~/", filter: text };
  return { dir: text.slice(0, idx + 1), filter: text.slice(idx + 1) };
}

/** The absolute home folder, read off an entry listed under "~/" (its parent). */
export function homeFromEntries(entries: readonly { path: string }[]): string | undefined {
  const first = entries.find((e) => e.path.startsWith("/"));
  if (!first) return undefined;
  const parent = first.path.replace(/\/+$/, "").replace(/\/[^/]+$/, "");
  return parent || "/";
}

/**
 * The folder above `dir` ("/a/b/" → "/a/"), null at "/". "~/" needs the absolute home to go up;
 * without it there is nothing above.
 */
export function parentDir(dir: string, home?: string): string | null {
  let d = asDir(dir);
  if (d === "~/") {
    if (!home) return null;
    d = asDir(home);
  } else if (d.startsWith("~/") && home) {
    d = asDir(`${home.replace(/\/+$/, "")}/${d.slice(2)}`);
  }
  if (d === "/") return null;
  const trimmed = d.replace(/\/+$/, "");
  const idx = trimmed.lastIndexOf("/");
  if (idx < 0) return d.startsWith("~/") ? "~/" : null;
  if (trimmed.startsWith("~") && idx === 1) return "~/";
  return idx === 0 ? "/" : `${trimmed.slice(0, idx)}/`;
}

/** Folder entries whose name contains the filter (case-insensitive), names starting with it first. */
export function filterFolders<T extends { name: string }>(entries: readonly T[], filter: string): T[] {
  const q = filter.trim().toLowerCase();
  if (!q) return [...entries];
  const starts: T[] = [];
  const contains: T[] = [];
  for (const e of entries) {
    const n = e.name.toLowerCase();
    if (n.startsWith(q)) starts.push(e);
    else if (n.includes(q)) contains.push(e);
  }
  return [...starts, ...contains];
}

export function basenameOfPath(path: string): string {
  return path.replace(/\/+$/, "").split("/").filter(Boolean).pop() ?? "";
}

/** Where an empty project is created on a device: ~/.ton618/workbench/<slug>. */
export function emptyProjectDir(name: string): string {
  const slug =
    name
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9._-]+/g, "-")
      .replace(/^-+|-+$/g, "") || "project";
  return `~/.ton618/workbench/${slug}`;
}

/* -------------------------------------------------------------------------- */
/* Project locations                                                           */
/* -------------------------------------------------------------------------- */

export interface LocationLike {
  targetId: string;
  path: string;
  primary: boolean;
  legacy?: boolean;
}

type ProjectWithLocations = Pick<Project, "targetId" | "cwd"> & { locations?: readonly LocationLike[] };

/**
 * Where a project lives, one entry per machine: the server's `locations` when present, else the
 * project's own target and folder (older servers). A cloud project has none of its own.
 */
export function projectLocations(project: ProjectWithLocations): LocationLike[] {
  if (project.locations && project.locations.length > 0) {
    return [...project.locations].sort((a, b) => Number(b.primary) - Number(a.primary));
  }
  if (project.targetId && project.cwd) {
    return [{ targetId: project.targetId, path: project.cwd, primary: true }];
  }
  return [];
}

export function locationOnTarget(
  project: ProjectWithLocations | null | undefined,
  targetId: string | undefined,
): LocationLike | undefined {
  if (!project || !targetId) return undefined;
  return projectLocations(project).find((l) => l.targetId === targetId);
}

/** True when a repository URL uses SSH (`ssh://…` or SCP `git@host:path`), which runs on devices rather than Cloud. */
export function isSSHRepoUrl(raw: string | undefined): boolean {
  const s = raw?.trim();
  if (!s) return false;
  return /^ssh:\/\//i.test(s) || /^[\w.-]+@[\w.-]+:/.test(s);
}

export interface UserGitHostTokenLike {
  host: string;
  allowSandbox?: boolean;
  expiresAt?: string | null;
  lastVerifiedAt?: string | null;
}

/**
 * Per-user Cloud readiness hint derived from the current user's own saved git host tokens (never
 * persisted on the shared project row, M5a/M5b).
 *
 * Host-level metadata can ONLY prove a negative (Cloud denied -> `false`). It NEVER returns `true`
 * on its own: an expired token, an unverified token, or a host-level `allowSandbox: true` flag does
 * not establish current repository-level Cloud access, so ordinary selection keeps the user's
 * chosen device (`undefined`). Positive Cloud switching requires a current repository probe result
 * (`meta.cloudReady === true`) or an explicit Cloud choice by the user.
 */
export function userCloudReadinessForProject(
  project: Pick<Project, "targetId" | "repoUrl">,
  userTokens: readonly UserGitHostTokenLike[] | undefined,
  nowMs: number = Date.now(),
): boolean | undefined {
  const url = project.repoUrl?.trim();
  if (!url) return undefined;
  if (isSSHRepoUrl(url)) return false;
  if (!userTokens || userTokens.length === 0) return undefined;
  const det = detectGitHostFromUrl(url);
  if (!det || det.kind === "github") return undefined;
  const tok = userTokens.find((t) => t.host.toLowerCase() === det.host.toLowerCase());
  if (!tok) return undefined;
  if (tok.expiresAt) {
    const expMs = Date.parse(tok.expiresAt);
    if (Number.isFinite(expMs) && expMs <= nowMs) {
      // Server ignores expired tokens (gitlab.go:123-126); treat as unknown.
      return undefined;
    }
  }
  if (!tok.allowSandbox) return false;
  return undefined;
}

export function isCloudProject(
  project: Pick<Project, "targetId" | "repoUrl">,
  opts?: { cloudReady?: boolean },
): boolean {
  const url = project.repoUrl?.trim();
  if (opts?.cloudReady === false) return false;
  return !project.targetId && Boolean(url) && !isSSHRepoUrl(url);
}

/**
 * One line for where a project lives: "Cloud", "Device (SSH)", "Devices only", "MacBook · ~/dev/web",
 * "2 machines" (the hover lists them), "No machine".
 */
export function locationSummary(
  project: ProjectWithLocations & Pick<Project, "repoUrl">,
  targetName: (id: string) => string | undefined,
  opts?: { cloudReady?: boolean },
): string {
  const locs = projectLocations(project);
  const cloud = isCloudProject(project, opts);
  if (locs.length === 0) {
    if (cloud) return "Cloud";
    if (!project.targetId && isSSHRepoUrl(project.repoUrl)) return "Device (SSH)";
    if (!project.targetId && project.repoUrl?.trim() && opts?.cloudReady === false) {
      return "Devices only";
    }
    return "No machine";
  }
  if (locs.length === 1 && !cloud) {
    const l = locs[0]!;
    const name = targetName(l.targetId) ?? "Machine";
    return `${name} · ${compactPath(l.path)}`;
  }
  const n = locs.length;
  const machines = `${n} ${n === 1 ? "machine" : "machines"}`;
  return cloud ? `Cloud · ${machines}` : machines;
}

/* -------------------------------------------------------------------------- */
/* Composer project ↔ machine                                                  */
/* -------------------------------------------------------------------------- */

/**
 * Picking a project in the composer: keep the machine when the project already lives there (or
 * the run is on cloud / a cloud machine); otherwise switch to the project's primary machine, or
 * to cloud ONLY when Cloud readiness is verified (`opts?.cloudReady === true`) or when no device
 * is currently selected and the project is not device-only. When a targetless HTTPS repo's Cloud
 * readiness is negative or unknown (ordinary reselection / reload, M5), NEVER switch a user's
 * chosen device over to Cloud. Returns the target to select, or null to keep the current one.
 */
export function targetForPickedProject(
  project: ProjectWithLocations & Pick<Project, "repoUrl">,
  current: { onCloud: boolean; targetId?: string | null },
  cloudTargetId: string,
  opts?: { cloudReady?: boolean; fallbackDeviceId?: string },
): string | null {
  const deviceOnly = isSSHRepoUrl(project.repoUrl) || opts?.cloudReady === false;
  // Cloud stays a deliberate choice for cloud-ready repo projects, except for folder-only or
  // device-only projects which belong on a device.
  if (current.onCloud && project.repoUrl?.trim() && !deviceOnly) return null;
  if (!current.onCloud && current.targetId && locationOnTarget(project, current.targetId)) return null;
  if (project.targetId) return project.targetId;
  if (deviceOnly) {
    // Keep the user's selected device; on Cloud, switch to a known/fallback device when available.
    if (!current.onCloud && current.targetId) return null;
    return projectLocations(project)[0]?.targetId ?? opts?.fallbackDeviceId ?? null;
  }
  // Targetless HTTPS repo: preserve an already-selected device unless Cloud readiness was
  // explicitly confirmed for this user (M5).
  if (!current.onCloud && current.targetId && opts?.cloudReady !== true) {
    return null;
  }
  if (isCloudProject(project, opts)) return cloudTargetId;
  return projectLocations(project)[0]?.targetId ?? null;
}

/**
 * The folder the composer works in on the active target: the project's location there, else
 * "" (the caller falls back to the target's default folder; a repo project is cloned or found by
 * the server on first run).
 */
export function projectCwdOnTarget(
  project: ProjectWithLocations | null | undefined,
  targetId: string | undefined,
): string {
  return locationOnTarget(project, targetId)?.path ?? "";
}

/**
 * The cwd sent when a thread is created. A repo project on any machine other than its primary
 * sends none: the server uses the recorded checkout there or clones it. Everything else sends the
 * folder the composer shows.
 */
export function threadCreateCwd(
  project: (Pick<Project, "targetId" | "repoUrl">) | null | undefined,
  activeTargetId: string | undefined,
  effectiveCwd: string,
): string | undefined {
  if (project && project.repoUrl?.trim() && project.targetId !== activeTargetId) return undefined;
  return effectiveCwd || undefined;
}

/** Subtitle of a device in the composer's machine menu while a project is selected. */
export function machineSubtitleForProject(
  project: (ProjectWithLocations & Pick<Project, "repoUrl">) | null | undefined,
  targetId: string,
): string | null {
  if (!project) return null;
  const loc = locationOnTarget(project, targetId);
  if (loc) return compactPath(loc.path);
  if (project.repoUrl?.trim()) return "Clones on first run";
  return null;
}

/** Composer project search: name, then path/repo matches. */
export function filterProjects<T extends Pick<Project, "name" | "cwd" | "repoUrl">>(
  projects: readonly T[],
  query: string,
): T[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...projects];
  const byName: T[] = [];
  const byOther: T[] = [];
  for (const p of projects) {
    if (p.name.toLowerCase().includes(q)) byName.push(p);
    else if ((p.repoUrl ?? "").toLowerCase().includes(q) || p.cwd.toLowerCase().includes(q)) byOther.push(p);
  }
  return [...byName, ...byOther];
}
