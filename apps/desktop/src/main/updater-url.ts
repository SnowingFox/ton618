import { DEFAULT_RELEASE_REPO } from "../shared/version";

const REPO_SEGMENT_RE = /^[A-Za-z0-9._-]+$/;

function normalizeRepo(repo: string): string | null {
  const clean = repo.trim().replace(/^\/+|\/+$/g, "");
  const parts = clean.split("/");
  if (parts.length !== 2) return null;
  if (parts.some((p) => !p || p === "." || p === ".." || !REPO_SEGMENT_RE.test(p))) return null;
  return `${parts[0]}/${parts[1]}`;
}

function hasPathTraversal(raw: string, pathname: string): boolean {
  const lower = raw.toLowerCase();
  return (
    pathname.includes("..") ||
    lower.includes("..") ||
    lower.includes("%2e") ||
    lower.includes("%2f") ||
    lower.includes("%5c") ||
    raw.includes("\\")
  );
}

/**
 * Verify a release asset download URL belongs strictly to
 * `https://github.com/<owner>/<repo>/releases/download/<tag>/<file>` (TON-285 / TON-297).
 */
export function isPinnedGitHubReleaseAssetUrl(
  raw: unknown,
  repo: string = DEFAULT_RELEASE_REPO,
): raw is string {
  if (typeof raw !== "string") return false;
  const pinned = normalizeRepo(repo);
  if (!pinned) return false;
  const trimmed = raw.trim();
  if (!trimmed) return false;
  let u: URL;
  try {
    u = new URL(trimmed);
  } catch {
    return false;
  }
  if (u.origin !== "https://github.com" || u.port !== "" || u.username || u.password) return false;
  if (hasPathTraversal(trimmed, u.pathname)) return false;
  const parts = u.pathname.replace(/^\/+/, "").split("/");
  if (parts.length !== 6) return false;
  return (
    `${parts[0]}/${parts[1]}`.toLowerCase() === pinned.toLowerCase() &&
    parts[2] === "releases" &&
    parts[3] === "download" &&
    parts[4] !== "" &&
    parts[5] !== ""
  );
}

/**
 * Pin `pageUrl` / `notesUrl` returned by `GET <server>/api/desktop/download` (TON-297):
 * accepts only URLs on `serverUrl`'s exact origin under `/downloads/` (including relative
 * `/downloads/...` paths) or official GitHub release URLs for `repo`. Rejects poisoned hosts,
 * scheme downgrades, userinfo URLs, and non-http(s) schemes by returning `fallback`.
 */
export function pinServerReleaseUrl(
  candidate: unknown,
  serverUrl: string,
  fallback: string,
  repo: string = DEFAULT_RELEASE_REPO,
): string {
  if (typeof candidate !== "string") return fallback;
  const trimmed = candidate.trim();
  if (!trimmed) return fallback;
  let expected: URL;
  try {
    expected = new URL(serverUrl);
  } catch {
    return fallback;
  }
  if (expected.protocol !== "https:" && expected.protocol !== "http:") return fallback;
  let parsed: URL;
  try {
    parsed = new URL(trimmed, expected.origin);
  } catch {
    return fallback;
  }
  if (parsed.username || parsed.password) return fallback;
  if (hasPathTraversal(trimmed, parsed.pathname)) return fallback;

  if (
    parsed.origin === expected.origin &&
    parsed.protocol === expected.protocol &&
    parsed.pathname.startsWith("/downloads/")
  ) {
    return parsed.href;
  }
  const pinned = normalizeRepo(repo);
  if (
    pinned &&
    parsed.origin === "https://github.com" &&
    parsed.port === "" &&
    parsed.pathname.toLowerCase().startsWith(`/${pinned.toLowerCase()}/releases/`)
  ) {
    return parsed.href;
  }
  return fallback;
}
