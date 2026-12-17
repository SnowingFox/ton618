import type { AuthSession } from "@galaxia/core";

/** A short, human label for where a session lives ("Chrome on macOS", "Desktop app", "CLI"). */
export function sessionDeviceLabel(session: Pick<AuthSession, "clientKind" | "userAgent">): string {
  if (session.clientKind === "desktop") return "Desktop app";
  if (session.clientKind === "cli") return "Command line (galaxia)";
  const ua = session.userAgent ?? "";
  const browser = browserName(ua);
  const os = osName(ua);
  if (browser && os) return `${browser} on ${os}`;
  return browser || (os ? `Browser on ${os}` : "Browser");
}

function browserName(ua: string): string {
  // Order matters: Edge and Opera also say Chrome, Chrome also says Safari.
  if (/Edg(e|A|iOS)?\//.test(ua)) return "Edge";
  if (/OPR\/|Opera/.test(ua)) return "Opera";
  if (/Firefox\/|FxiOS\//.test(ua)) return "Firefox";
  if (/Chrome\/|CriOS\/|Chromium\//.test(ua)) return "Chrome";
  if (/Safari\//.test(ua) && /Version\//.test(ua)) return "Safari";
  return "";
}

function osName(ua: string): string {
  if (/iPhone|iPad|iPod/.test(ua)) return "iOS";
  if (/Android/.test(ua)) return "Android";
  if (/Mac OS X|Macintosh/.test(ua)) return "macOS";
  if (/Windows/.test(ua)) return "Windows";
  if (/CrOS/.test(ua)) return "ChromeOS";
  if (/Linux/.test(ua)) return "Linux";
  return "";
}

/** The current session first, then the most recently used. */
export function sortSessions(list: readonly AuthSession[]): AuthSession[] {
  return [...list].sort((a, b) => {
    if (a.current !== b.current) return a.current ? -1 : 1;
    return Date.parse(b.lastSeenAt) - Date.parse(a.lastSeenAt);
  });
}
