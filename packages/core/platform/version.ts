export const DEFAULT_RELEASE_REPO = "SnowingFox/ton618";

const SEMVER_RE =
  /^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$/;
const GIT_DESCRIBE_PRE_RE = /^\d+-g[0-9a-f]+(-dirty)?$/i;

export interface ParsedSemver {
  major: number;
  minor: number;
  patch: number;
  prerelease: string[];
}

export function normalizeVersion(raw: string): string {
  return raw.trim().replace(/^v/i, "");
}

/**
 * Parse a semver release string (`0.1.0`, `v0.2.0-rc.1`).
 * Returns null for dev/source builds (`dev`, `0.1.0-14-gf1415e96`, `0.1.0-dev`)
 * so source builds never spuriously report updates or downgrade.
 */
export function parseSemver(raw: string): ParsedSemver | null {
  const match = SEMVER_RE.exec(raw.trim());
  if (!match) return null;

  const prereleaseRaw = match[4];
  if (
    prereleaseRaw &&
    (GIT_DESCRIBE_PRE_RE.test(prereleaseRaw) ||
      prereleaseRaw.toLowerCase() === "dev" ||
      prereleaseRaw.toLowerCase() === "dirty")
  ) {
    return null;
  }

  return {
    major: Number(match[1]),
    minor: Number(match[2]),
    patch: Number(match[3]),
    prerelease: prereleaseRaw ? prereleaseRaw.split(".") : [],
  };
}

export function isReleaseVersion(raw: string): boolean {
  return parseSemver(raw) !== null;
}

function comparePrereleaseIdent(left: string, right: string): number {
  const leftNum = /^\d+$/.test(left);
  const rightNum = /^\d+$/.test(right);
  if (leftNum && rightNum) {
    return Number(left) - Number(right);
  }
  if (leftNum) return -1;
  if (rightNum) return 1;
  return left.localeCompare(right);
}

/**
 * Compare two semver versions.
 * Returns `< 0` if `left < right`, `0` if equal or unparseable, `> 0` if `left > right`.
 */
export function compareVersions(left: string, right: string): number {
  const l = parseSemver(left);
  const r = parseSemver(right);
  if (!l || !r) return 0;

  if (l.major !== r.major) return l.major - r.major;
  if (l.minor !== r.minor) return l.minor - r.minor;
  if (l.patch !== r.patch) return l.patch - r.patch;

  if (l.prerelease.length === 0 && r.prerelease.length === 0) return 0;
  if (l.prerelease.length === 0) return 1;
  if (r.prerelease.length === 0) return -1;

  const maxLen = Math.max(l.prerelease.length, r.prerelease.length);
  for (let i = 0; i < maxLen; i += 1) {
    const lp = l.prerelease[i];
    const rp = r.prerelease[i];
    if (lp === undefined) return -1;
    if (rp === undefined) return 1;
    const cmp = comparePrereleaseIdent(lp, rp);
    if (cmp !== 0) return cmp;
  }
  return 0;
}

/** True iff both versions parse as valid release semver and `latest > current`. */
export function isNewerVersion(latest: string, current: string): boolean {
  if (!parseSemver(latest) || !parseSemver(current)) return false;
  return compareVersions(latest, current) > 0;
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
