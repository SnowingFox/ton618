// The developer devtool's log of recent API calls: a ring buffer fed by the optional
// GalaxiaApiClient request listener (api/request-listeners.ts). Only plain facts are kept
// (method, path without its query, status, timing), so no header, body or credential can
// reach it or the copied debug info.

import { useStore } from "zustand";
import { createStore } from "zustand/vanilla";
import { addApiRequestListener, type ApiRequestEvent } from "../api/request-listeners";

/** How many requests the devtool keeps. */
export const DEVTOOL_REQUEST_LIMIT = 50;

export interface DevToolRequestRecord {
  /** Monotonic sequence number, unique for the page lifetime. */
  seq: number;
  method: string;
  path: string;
  status: number | null;
  failure?: "network" | "aborted";
  startedAt: number;
  durationMs: number;
  mockSession?: boolean;
}

export interface DevToolRequestState {
  /** Newest last. */
  records: readonly DevToolRequestRecord[];
  /** Requests recorded since load (or the last clear), including dropped ones. */
  total: number;
}

export const devToolRequestStore = createStore<DevToolRequestState>(() => ({
  records: [],
  total: 0,
}));

let nextSeq = 1;

// Capability-bearing segments never land in the log (invite links, sign-in codes).
const CAPABILITY_SEGMENTS: ReadonlyArray<[RegExp, string]> = [
  [/^(\/api\/invitations\/)[^/]+(\/(?:accept|decline))$/, "$1{id}$2"],
];

/** Path without query string or fragment, with capability segments redacted. */
export function sanitizeRequestPath(path: string): string {
  let clean = path.split(/[?#]/, 1)[0] ?? "";
  for (const [pattern, replacement] of CAPABILITY_SEGMENTS) {
    clean = clean.replace(pattern, replacement);
  }
  return clean;
}

export function recordDevToolRequest(event: ApiRequestEvent): void {
  const record: DevToolRequestRecord = {
    seq: nextSeq++,
    method: event.method.toUpperCase(),
    path: sanitizeRequestPath(event.path),
    status: event.status,
    ...(event.failure ? { failure: event.failure } : {}),
    startedAt: event.startedAt,
    durationMs: Math.max(0, Math.round(event.durationMs)),
    ...(event.mockSession ? { mockSession: true } : {}),
  };
  devToolRequestStore.setState((state) => ({
    records: [...state.records, record].slice(-DEVTOOL_REQUEST_LIMIT),
    total: state.total + 1,
  }));
}

export function clearDevToolRequests(): void {
  devToolRequestStore.setState({ records: [], total: 0 });
}

let detach: (() => void) | null = null;

/** Starts recording API calls (idempotent); returns a function that stops it. */
export function startDevToolRequestLog(): () => void {
  if (!detach) {
    detach = addApiRequestListener(recordDevToolRequest);
  }
  return stopDevToolRequestLog;
}

export function stopDevToolRequestLog(): void {
  detach?.();
  detach = null;
}

export function useDevToolRequests(): DevToolRequestState {
  return useStore(devToolRequestStore);
}
