export const DEFAULT_RELEASE_REPO = "SnowingFox/ton618";

const SEMVER_RE =
  /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;
const GIT_DESCRIBE_PRE_RE = /^\d+-g[0-9a-f]+(-dirty)?$/i;

export function normalizeVersion(raw: string): string {
  return raw.trim().replace(/^v/i, "");
}

function parseSemver(raw: string): {
  major: number;
  minor: number;
  patch: number;
  prerelease: string[];
} | null {
  const match = SEMVER_RE.exec(raw.trim());
  if (!match) return null;
  const pre = match[4];
  if (
    pre &&
    (GIT_DESCRIBE_PRE_RE.test(pre) ||
      pre.toLowerCase() === "dev" ||
      pre.toLowerCase() === "dirty")
  ) {
    return null;
  }
  return {
    major: Number(match[1]),
    minor: Number(match[2]),
    patch: Number(match[3]),
    prerelease: pre ? pre.split(".") : [],
  };
}

function compareIdent(a: string, b: string): number {
  const aNum = /^\d+$/.test(a);
  const bNum = /^\d+$/.test(b);
  if (aNum && bNum) return Number(a) - Number(b);
  if (aNum) return -1;
  if (bNum) return 1;
  return a.localeCompare(b);
}

export function isNewerVersion(latest: string, current: string): boolean {
  const l = parseSemver(latest);
  const c = parseSemver(current);
  if (!l || !c) return false;
  if (l.major !== c.major) return l.major > c.major;
  if (l.minor !== c.minor) return l.minor > c.minor;
  if (l.patch !== c.patch) return l.patch > c.patch;
  if (l.prerelease.length === 0 && c.prerelease.length === 0) return false;
  if (l.prerelease.length === 0) return true;
  if (c.prerelease.length === 0) return false;
  const len = Math.max(l.prerelease.length, c.prerelease.length);
  for (let i = 0; i < len; i += 1) {
    const lp = l.prerelease[i];
    const cp = c.prerelease[i];
    if (lp === undefined) return false;
    if (cp === undefined) return true;
    const cmp = compareIdent(lp, cp);
    if (cmp !== 0) return cmp > 0;
  }
  return false;
}

export function getReleaseNotesUrl(
  version?: string,
  repo: string = DEFAULT_RELEASE_REPO,
): string {
  const cleanRepo = repo.replace(/^\/+|\/+$/g, "") || DEFAULT_RELEASE_REPO;
  const cleanVersion = version ? normalizeVersion(version) : "";
  if (!cleanVersion) {
    return `https://github.com/${cleanRepo}/releases`;
  }
  return `https://github.com/${cleanRepo}/releases/tag/v${encodeURIComponent(cleanVersion)}`;
}
