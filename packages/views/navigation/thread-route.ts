import { isWorkstream } from "@ton618/core";

export interface ThreadRouteTarget {
  id: string;
  isCaptain?: boolean;
  captainKind?: string;
}

/**
 * Static sub-routes under `/captains` that are not individual captain thread IDs.
 * Kept in sync with `Ton618Routes` in `packages/views/routes.tsx`.
 */
export const CAPTAINS_STATIC_SEGMENTS: ReadonlySet<string> = new Set([
  "outcomes",
  "automations",
]);

/**
 * Canonical in-app route path for any thread:
 * - Workstreams (`isCaptain && captainKind === "workstream"`): `/workstreams/:id`
 * - Personal captains (`isCaptain`): `/captains/:id`
 * - Regular / crew threads: `/threads/:id`
 */
export function threadRoutePath(thread: ThreadRouteTarget): string {
  if (isWorkstream(thread)) return `/workstreams/${thread.id}`;
  if (thread.isCaptain) return `/captains/${thread.id}`;
  return `/threads/${thread.id}`;
}

/**
 * Canonical in-app route path when the target is already known to be a captain/bot
 * (e.g. a `CaptainCard`, `WorkstreamCard`, or a captain ID with optional `captainKind`).
 */
export function captainRoutePath(
  captain: { id: string; captainKind?: string } | string,
): string {
  if (typeof captain === "string") return `/captains/${captain}`;
  return captain.captainKind === "workstream"
    ? `/workstreams/${captain.id}`
    : `/captains/${captain.id}`;
}

/** Canonical in-app route path for a workstream thread ID. */
export function workstreamRoutePath(id: string): string {
  return `/workstreams/${id}`;
}

function decodeSegment(segment: string): string {
  try {
    return decodeURIComponent(segment);
  } catch {
    return segment;
  }
}

/**
 * Captain or workstream thread ID from `/captains/:id`, `/workstreams/:id`, or legacy `/bots/:id`
 * (excluding static `/captains/outcomes` and `/captains/automations`), else `null`.
 */
export function botIdFromPathname(pathname: string): string | null {
  const clean = pathname.split(/[?#]/, 1)[0] ?? "";
  const match = /^\/(workstreams|captains|bots)\/([^/]+)\/?$/.exec(clean);
  if (!match?.[1] || !match[2]) return null;
  const [, section, rawId] = match;
  if (section === "captains" && CAPTAINS_STATIC_SEGMENTS.has(rawId)) {
    return null;
  }
  return decodeSegment(rawId) || null;
}

/**
 * Which chat route `pathname` is (`/workstreams/:id`, `/captains/:id`, legacy `/bots/:id`), else
 * null. The page draws that layout from the first frame (TON-345); the route redirects when the
 * loaded thread disagrees.
 */
export function chatRouteKindFromPathname(
  pathname: string,
): "workstream" | "captain" | "bot" | null {
  if (!botIdFromPathname(pathname)) return null;
  const section = (pathname.split(/[?#]/, 1)[0] ?? "").split("/")[1];
  if (section === "workstreams") return "workstream";
  if (section === "captains") return "captain";
  return "bot";
}

/**
 * True when `pathname` is viewing `threadId` on `/threads/:id`, `/captains/:id`,
 * `/workstreams/:id`, or legacy `/bots/:id`.
 */
export function isPathnameForThread(pathname: string, threadId: string): boolean {
  if (!threadId) return false;
  const clean = pathname.split(/[?#]/, 1)[0] ?? "";
  const match = /^\/(threads|captains|workstreams|bots)\/([^/]+)\/?$/.exec(clean);
  if (!match?.[1] || !match[2]) return false;
  const [, section, rawId] = match;
  if (section === "captains" && CAPTAINS_STATIC_SEGMENTS.has(rawId)) {
    return false;
  }
  return decodeSegment(rawId) === threadId;
}

export type ThreadRouteKind = "thread" | "captain" | "workstream" | "legacy-bot";

/**
 * Computes the canonical `replace` redirect target for a thread/bot route once thread metadata
 * is available (or on legacy `/bots/:id` lookup error), preserving `search` and `hash`.
 * Returns `null` when the current route is already canonical or still waiting for metadata.
 */
export function resolveThreadRouteRedirect(params: {
  routeKind: ThreadRouteKind;
  threadId: string | undefined;
  thread?: ThreadRouteTarget;
  isError?: boolean;
  search?: string;
  hash?: string;
}): string | null {
  const {
    routeKind,
    threadId,
    thread,
    isError = false,
    search = "",
    hash = "",
  } = params;
  const suffix = `${search}${hash}`;
  if (!threadId) {
    return routeKind === "legacy-bot" ? "/captains" : null;
  }
  if (thread) {
    const canonical = threadRoutePath(thread);
    // The page keys everything by its address, and updates name the id (TON-360).
    if (thread.id !== threadId) return `${canonical}${suffix}`;
    switch (routeKind) {
      case "thread":
        return thread.isCaptain ? `${canonical}${suffix}` : null;
      case "captain":
        return !thread.isCaptain || isWorkstream(thread)
          ? `${canonical}${suffix}`
          : null;
      case "workstream":
        return !isWorkstream(thread) ? `${canonical}${suffix}` : null;
      case "legacy-bot":
        return `${canonical}${suffix}`;
    }
  }
  if (routeKind === "legacy-bot" && isError) {
    return `${captainRoutePath(threadId)}${suffix}`;
  }
  return null;
}
