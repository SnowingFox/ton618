import { z } from "zod";
import type {
  WSClientMessage,
  WSServerMessage,
  WorkspaceEvent,
} from "../protocol/events";
import { getActiveWorkspaceId } from "../stores/workspace-store";

export type WSConnectionStatus =
  | "idle"
  | "connecting"
  | "connected"
  | "reconnecting"
  | "closed";

const DEFAULT_PING_INTERVAL_MS = 25_000;
/**
 * How long a ping may go unanswered before the socket counts as half-open (laptop sleep, NAT
 * timeout: readyState stays OPEN but nothing arrives) and is replaced (TON-42).
 */
const DEFAULT_PONG_TIMEOUT_MS = 10_000;
const DEFAULT_INITIAL_RECONNECT_MS = 1_000;
const DEFAULT_MAX_RECONNECT_MS = 15_000;
const DEFAULT_JITTER_RATIO = 0.2;

const WS_OPEN = 1;

const wsServerMessageEnvelopeSchema = z.object({
  type: z.enum([
    "hello",
    "replay_start",
    "event",
    "replay_end",
    "pong",
    "error",
  ]),
});

const workspaceEventEnvelopeSchema = z.object({
  type: z.enum([
    "thread.created",
    "thread.updated",
    "thread.deleted",
    // Clone / prepare progress of a thread's project checkout (TON-77).
    "thread.checkout",
    "target.status",
    "node.status",
    "quota.updated",
    "providers.updated",
    // Background jobs (harness installs) — previously dropped here,
    // so the jobs indicator never saw live progress.
    "job.started",
    "job.progress",
    "job.completed",
    "job.failed",
    "git.changed",
    "projects.updated",
    "machine.updated",
    "machine.deleted",
    "prebuild.updated",
    "billing.updated",
    "device.pairing",
    // Desktop browser tab list (`ton browser`), so thread views follow agent tabs live.
    "browser.tabs",
    // Connector runner status (Settings → Connectors follows it live).
    "connectors.updated",
    // A chat account was linked to / unlinked from me (TON-131).
    "connector.account_linked",
    "connector.account_unlinked",
    // Issues (board / sub-issues / links / comments).
    "issue.created",
    "issue.updated",
    "issue.deleted",
    // Captain flows (Overview flow graph).
    "flow.created",
    "flow.updated",
    "flow.deleted",
    // Automations and wake-ups (TON-168).
    "automation.created",
    "automation.updated",
    "automation.deleted",
    "automation.run",
    "wakeup.changed",
    // Captain outcomes (board cards, Outcomes tab, proposal cards).
    "outcome.created",
    "outcome.updated",
    "outcome.deleted",
    // Captain Drive (Overview card, Drive tab) (TON-222).
    "drive.updated",
    // Captain & Workstream Memory (Overview card, Memory tab) (TON-245).
    "memory.updated",
    // Keepalive reply to our ping, not a workspace event (see the pong deadline below).
    "pong",
  ]),
});

function normalizeWsBaseUrl(wsBaseUrl: string): string {
  const trimmed = wsBaseUrl.replace(/\/+$/, "");
  if (trimmed.startsWith("http://")) {
    return `ws://${trimmed.slice("http://".length)}`;
  }
  if (trimmed.startsWith("https://")) {
    return `wss://${trimmed.slice("https://".length)}`;
  }
  return trimmed;
}

/**
 * Append the auth token as `?token=`: browsers cannot set an Authorization
 * header on a WebSocket, so the server also reads the token from the query.
 * Without a token the URL is unchanged (the local owner on loopback needs none).
 */
export function withWsToken(
  url: string,
  getAuthToken?: () => string | null | undefined,
): string {
  const token = getAuthToken?.()?.trim();
  if (!token) return url;
  const sep = url.includes("?") ? "&" : "?";
  return `${url}${sep}token=${encodeURIComponent(token)}`;
}

/**
 * Append the active workspace ID as `?workspaceId=` / `&workspaceId=` so multi-workspace
 * sessions bind WebSocket connections to the selected workspace.
 */
export function withWsWorkspace(
  url: string,
  getWorkspaceId: () => string | null | undefined = getActiveWorkspaceId,
): string {
  const workspaceId = getWorkspaceId?.()?.trim();
  if (!workspaceId) return url;
  const sep = url.includes("?") ? "&" : "?";
  return `${url}${sep}workspaceId=${encodeURIComponent(workspaceId)}`;
}

export interface CloudSandboxWsOptions {
  params?: Record<string, string | number | undefined>;
  getAuthToken?: () => string | null | undefined;
  getWorkspaceId?: () => string | null | undefined;
}

/**
 * Build the authenticated WebSocket URL for an interactive cloud sandbox session
 * (`/ws/cloud/sandboxes/{id}/shell` or `/ws/cloud/sandboxes/{id}/desktop`).
 */
export function buildCloudSandboxWsUrl(
  wsBaseUrl: string,
  sandboxId: string,
  kind: "shell" | "desktop",
  opts?: CloudSandboxWsOptions,
): string;
export function buildCloudSandboxWsUrl(
  wsBaseUrl: string,
  sandboxId: string,
  kind: "shell" | "desktop",
  params?: Record<string, string | number | undefined>,
  getAuthToken?: () => string | null | undefined,
  getWorkspaceId?: () => string | null | undefined,
): string;
export function buildCloudSandboxWsUrl(
  wsBaseUrl: string,
  sandboxId: string,
  kind: "shell" | "desktop",
  paramsOrOpts?: Record<string, string | number | undefined> | CloudSandboxWsOptions,
  getAuthTokenArg?: () => string | null | undefined,
  getWorkspaceIdArg?: () => string | null | undefined,
): string {
  const isOpts =
    paramsOrOpts !== undefined &&
    getAuthTokenArg === undefined &&
    getWorkspaceIdArg === undefined &&
    ("getAuthToken" in paramsOrOpts || "getWorkspaceId" in paramsOrOpts || "params" in paramsOrOpts);
  const opts = isOpts ? (paramsOrOpts as CloudSandboxWsOptions) : undefined;
  const params = isOpts ? opts?.params : (paramsOrOpts as Record<string, string | number | undefined> | undefined);
  const getAuthToken = isOpts ? opts?.getAuthToken : getAuthTokenArg;
  const getWorkspaceId = (isOpts ? opts?.getWorkspaceId : getWorkspaceIdArg) ?? getActiveWorkspaceId;

  const base = normalizeWsBaseUrl(wsBaseUrl);
  const qs = new URLSearchParams();
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      if (v !== undefined && String(v).trim() !== "") {
        qs.set(k, String(v));
      }
    }
  }
  const query = qs.toString();
  const path = `${base}/ws/cloud/sandboxes/${encodeURIComponent(sandboxId)}/${kind}${query ? `?${query}` : ""}`;
  return withWsWorkspace(withWsToken(path, getAuthToken), getWorkspaceId);
}

export function computeBackoffDelayMs(
  attempt: number,
  initialMs = DEFAULT_INITIAL_RECONNECT_MS,
  maxMs = DEFAULT_MAX_RECONNECT_MS,
  jitterRatio = DEFAULT_JITTER_RATIO,
  randomFn: () => number = Math.random,
): number {
  const exponent = Math.max(0, attempt);
  const base = Math.min(maxMs, initialMs * Math.pow(2, exponent));
  const jitter = base * jitterRatio * (randomFn() * 2 - 1);
  return Math.max(100, Math.round(base + jitter));
}

export interface ThreadWSClientOptions {
  wsBaseUrl: string;
  threadId: string;
  initialAfterSeq?: number;
  getAfterSeq?: () => number;
  pingIntervalMs?: number;
  /** Close and reconnect when a ping gets no pong within this time (default 10s). */
  pongTimeoutMs?: number;
  initialReconnectDelayMs?: number;
  maxReconnectDelayMs?: number;
  jitterRatio?: number;
  WebSocketImpl?: typeof WebSocket;
  /** Auth token sent as `?token=` (API key or turn token); none for the local owner. */
  getAuthToken?: () => string | null | undefined;
  /** Active workspace ID sent as `?workspaceId=`; defaults to `getActiveWorkspaceId`. */
  getWorkspaceId?: () => string | null | undefined;
}

export class ThreadWSClient {
  readonly wsBaseUrl: string;
  readonly threadId: string;

  private readonly getAfterSeq?: () => number;
  private readonly getAuthToken?: () => string | null | undefined;
  private readonly getWorkspaceId: () => string | null | undefined;
  private readonly pingIntervalMs: number;
  private readonly pongTimeoutMs: number;
  private readonly initialReconnectDelayMs: number;
  private readonly maxReconnectDelayMs: number;
  private readonly jitterRatio: number;
  private readonly WebSocketCtor: typeof WebSocket;

  private socket: WebSocket | null = null;
  private status: WSConnectionStatus = "idle";
  private lastSeq: number;
  private reconnectAttempt = 0;
  private manuallyClosed = false;
  private pingTimer: ReturnType<typeof setInterval> | null = null;
  private pongTimer: ReturnType<typeof setTimeout> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;

  private readonly messageListeners = new Set<(msg: WSServerMessage) => void>();
  private readonly statusListeners = new Set<
    (status: WSConnectionStatus) => void
  >();

  constructor(options: ThreadWSClientOptions) {
    this.wsBaseUrl = normalizeWsBaseUrl(options.wsBaseUrl);
    this.threadId = options.threadId;
    this.lastSeq = Math.max(0, options.initialAfterSeq ?? 0);
    this.getAfterSeq = options.getAfterSeq;
    this.getAuthToken = options.getAuthToken;
    this.getWorkspaceId = options.getWorkspaceId ?? getActiveWorkspaceId;
    this.pingIntervalMs = options.pingIntervalMs ?? DEFAULT_PING_INTERVAL_MS;
    this.pongTimeoutMs = options.pongTimeoutMs ?? DEFAULT_PONG_TIMEOUT_MS;
    this.initialReconnectDelayMs =
      options.initialReconnectDelayMs ?? DEFAULT_INITIAL_RECONNECT_MS;
    this.maxReconnectDelayMs =
      options.maxReconnectDelayMs ?? DEFAULT_MAX_RECONNECT_MS;
    this.jitterRatio = options.jitterRatio ?? DEFAULT_JITTER_RATIO;
    this.WebSocketCtor = options.WebSocketImpl ?? globalThis.WebSocket;
  }

  getStatus(): WSConnectionStatus {
    return this.status;
  }

  getLastSeq(): number {
    return Math.max(this.lastSeq, this.getAfterSeq?.() ?? 0);
  }

  setLastSeq(seq: number): void {
    if (Number.isFinite(seq) && seq > this.lastSeq) {
      this.lastSeq = seq;
    }
  }

  onMessage(listener: (msg: WSServerMessage) => void): () => void {
    this.messageListeners.add(listener);
    return () => {
      this.messageListeners.delete(listener);
    };
  }

  onStatusChange(listener: (status: WSConnectionStatus) => void): () => void {
    this.statusListeners.add(listener);
    return () => {
      this.statusListeners.delete(listener);
    };
  }

  connect(): void {
    this.manuallyClosed = false;
    this.clearReconnectTimer();
    this.teardownSocket();

    const afterSeq = this.getLastSeq();
    const url = withWsWorkspace(
      withWsToken(
        `${this.wsBaseUrl}/ws/threads/${encodeURIComponent(this.threadId)}?after_seq=${afterSeq}`,
        this.getAuthToken,
      ),
      this.getWorkspaceId,
    );

    this.setStatus(this.reconnectAttempt > 0 ? "reconnecting" : "connecting");

    let ws: WebSocket;
    try {
      ws = new this.WebSocketCtor(url);
    } catch {
      // A synchronous throw (bad URL, blocked scheme) used to leave the client with no socket
      // and no reconnect scheduled (TON-42).
      this.scheduleReconnect();
      return;
    }
    this.socket = ws;

    ws.onopen = () => {
      if (this.socket !== ws) return;
      // The backoff resets on the first valid frame, not here: a server that accepts and then
      // closes at once would otherwise be retried every second forever (TON-42).
      this.setStatus("connected");
      this.startPingTimer();
    };

    ws.onmessage = (event: MessageEvent) => {
      if (this.socket !== ws) return;
      if (typeof event.data !== "string") return;
      let parsed: unknown;
      try {
        parsed = JSON.parse(event.data);
      } catch {
        return;
      }
      const envelope = wsServerMessageEnvelopeSchema.safeParse(parsed);
      if (!envelope.success) {
        return;
      }
      this.reconnectAttempt = 0;
      const msg = parsed as WSServerMessage;
      if (msg.type === "pong") {
        this.stopPongTimer();
      }
      if (msg.type === "event" && typeof msg.seq === "number") {
        this.setLastSeq(msg.seq);
      }
      for (const listener of this.messageListeners) {
        listener(msg);
      }
    };

    ws.onerror = () => {
      // Close event handles teardown and reconnect scheduling.
    };

    ws.onclose = () => {
      if (this.socket !== ws) return;
      this.stopPingTimer();
      this.stopPongTimer();
      this.socket = null;
      if (this.manuallyClosed) {
        this.setStatus("closed");
        return;
      }
      this.scheduleReconnect();
    };
  }

  send(msg: WSClientMessage): boolean {
    if (!this.socket || this.socket.readyState !== WS_OPEN) {
      return false;
    }
    this.socket.send(JSON.stringify(msg));
    return true;
  }

  close(): void {
    this.manuallyClosed = true;
    this.clearReconnectTimer();
    this.stopPingTimer();
    this.stopPongTimer();
    this.teardownSocket();
    this.setStatus("closed");
  }

  private setStatus(next: WSConnectionStatus): void {
    if (this.status === next) return;
    this.status = next;
    for (const listener of this.statusListeners) {
      listener(next);
    }
  }

  private startPingTimer(): void {
    this.stopPingTimer();
    this.pingTimer = setInterval(() => {
      if (this.send({ type: "ping", ts: new Date().toISOString() })) {
        this.startPongTimer();
      }
    }, this.pingIntervalMs);
  }

  private stopPingTimer(): void {
    if (this.pingTimer !== null) {
      clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
  }

  /** Replace a socket whose ping went unanswered: it is half-open and delivers nothing. */
  private startPongTimer(): void {
    if (this.pongTimer !== null) return; // an earlier ping is still waiting for its pong
    this.pongTimer = setTimeout(() => {
      this.pongTimer = null;
      if (this.manuallyClosed || !this.socket) return;
      this.stopPingTimer();
      this.teardownSocket();
      this.scheduleReconnect();
    }, this.pongTimeoutMs);
  }

  private stopPongTimer(): void {
    if (this.pongTimer !== null) {
      clearTimeout(this.pongTimer);
      this.pongTimer = null;
    }
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private teardownSocket(): void {
    const existing = this.socket;
    if (!existing) return;
    this.socket = null;
    existing.onopen = null;
    existing.onmessage = null;
    existing.onerror = null;
    existing.onclose = null;
    closeSocketQuietly(existing);
  }

  private scheduleReconnect(): void {
    this.clearReconnectTimer();
    const delay = computeBackoffDelayMs(
      this.reconnectAttempt,
      this.initialReconnectDelayMs,
      this.maxReconnectDelayMs,
      this.jitterRatio,
    );
    this.reconnectAttempt += 1;
    this.setStatus("reconnecting");
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.manuallyClosed) {
        this.connect();
      }
    }, delay);
  }
}

export interface WorkspaceWSClientOptions {
  wsBaseUrl: string;
  pingIntervalMs?: number;
  /** Close and reconnect when a ping gets no pong within this time (default 10s). */
  pongTimeoutMs?: number;
  initialReconnectDelayMs?: number;
  maxReconnectDelayMs?: number;
  jitterRatio?: number;
  WebSocketImpl?: typeof WebSocket;
  /** Auth token sent as `?token=` (API key or turn token); none for the local owner. */
  getAuthToken?: () => string | null | undefined;
  /** Active workspace ID sent as `?workspaceId=`; defaults to `getActiveWorkspaceId`. */
  getWorkspaceId?: () => string | null | undefined;
}

export class WorkspaceWSClient {
  readonly wsBaseUrl: string;

  private readonly getAuthToken?: () => string | null | undefined;
  private readonly getWorkspaceId: () => string | null | undefined;
  private readonly pingIntervalMs: number;
  private readonly pongTimeoutMs: number;
  private readonly initialReconnectDelayMs: number;
  private readonly maxReconnectDelayMs: number;
  private readonly jitterRatio: number;
  private readonly WebSocketCtor: typeof WebSocket;

  private socket: WebSocket | null = null;
  private status: WSConnectionStatus = "idle";
  private connectedWorkspaceId: string | null = null;
  private reconnectAttempt = 0;
  private manuallyClosed = false;
  private pingTimer: ReturnType<typeof setInterval> | null = null;
  private pongTimer: ReturnType<typeof setTimeout> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;

  private readonly eventListeners = new Set<(event: WorkspaceEvent) => void>();
  private readonly statusListeners = new Set<
    (status: WSConnectionStatus) => void
  >();

  constructor(options: WorkspaceWSClientOptions) {
    this.wsBaseUrl = normalizeWsBaseUrl(options.wsBaseUrl);
    this.getAuthToken = options.getAuthToken;
    this.getWorkspaceId = options.getWorkspaceId ?? getActiveWorkspaceId;
    this.pingIntervalMs = options.pingIntervalMs ?? DEFAULT_PING_INTERVAL_MS;
    this.pongTimeoutMs = options.pongTimeoutMs ?? DEFAULT_PONG_TIMEOUT_MS;
    this.initialReconnectDelayMs =
      options.initialReconnectDelayMs ?? DEFAULT_INITIAL_RECONNECT_MS;
    this.maxReconnectDelayMs =
      options.maxReconnectDelayMs ?? DEFAULT_MAX_RECONNECT_MS;
    this.jitterRatio = options.jitterRatio ?? DEFAULT_JITTER_RATIO;
    this.WebSocketCtor = options.WebSocketImpl ?? globalThis.WebSocket;
  }

  getStatus(): WSConnectionStatus {
    return this.status;
  }

  getConnectedWorkspaceId(): string | null {
    return this.connectedWorkspaceId;
  }

  onEvent(listener: (event: WorkspaceEvent) => void): () => void {
    this.eventListeners.add(listener);
    return () => {
      this.eventListeners.delete(listener);
    };
  }

  onStatusChange(listener: (status: WSConnectionStatus) => void): () => void {
    this.statusListeners.add(listener);
    return () => {
      this.statusListeners.delete(listener);
    };
  }

  connect(): void {
    this.manuallyClosed = false;
    this.clearReconnectTimer();
    this.teardownSocket();

    const workspaceId = this.getWorkspaceId?.()?.trim() || null;
    this.connectedWorkspaceId = workspaceId;
    const url = withWsWorkspace(
      withWsToken(`${this.wsBaseUrl}/ws/events`, this.getAuthToken),
      () => workspaceId,
    );
    this.setStatus(this.reconnectAttempt > 0 ? "reconnecting" : "connecting");

    let ws: WebSocket;
    try {
      ws = new this.WebSocketCtor(url);
    } catch {
      // A synchronous throw (bad URL, blocked scheme) used to leave the client with no socket
      // and no reconnect scheduled (TON-42).
      this.scheduleReconnect();
      return;
    }
    this.socket = ws;

    ws.onopen = () => {
      if (this.socket !== ws) return;
      // The backoff resets on the first valid frame, not here: a server that accepts and then
      // closes at once would otherwise be retried every second forever (TON-42).
      this.setStatus("connected");
      this.startPingTimer();
    };

    ws.onmessage = (event: MessageEvent) => {
      if (this.socket !== ws) return;
      if (typeof event.data !== "string") return;
      let parsed: unknown;
      try {
        parsed = JSON.parse(event.data);
      } catch {
        return;
      }
      const envelope = workspaceEventEnvelopeSchema.safeParse(parsed);
      if (!envelope.success) {
        return;
      }
      this.reconnectAttempt = 0;
      if (envelope.data.type === "pong") {
        this.stopPongTimer();
        return;
      }
      const workspaceEvent = parsed as WorkspaceEvent;
      for (const listener of this.eventListeners) {
        listener(workspaceEvent);
      }
    };

    ws.onerror = () => {
      // Reconnect handled by onclose.
    };

    ws.onclose = () => {
      if (this.socket !== ws) return;
      this.stopPingTimer();
      this.stopPongTimer();
      this.socket = null;
      if (this.manuallyClosed) {
        this.setStatus("closed");
        return;
      }
      this.scheduleReconnect();
    };
  }

  /** Force an immediate reconnect (e.g. after switching active workspace). */
  reconnect(): void {
    this.reconnectAttempt = 0;
    this.connect();
  }

  close(): void {
    this.manuallyClosed = true;
    this.clearReconnectTimer();
    this.stopPingTimer();
    this.stopPongTimer();
    this.teardownSocket();
    this.setStatus("closed");
  }

  private setStatus(next: WSConnectionStatus): void {
    if (this.status === next) return;
    this.status = next;
    for (const listener of this.statusListeners) {
      listener(next);
    }
  }

  private startPingTimer(): void {
    this.stopPingTimer();
    this.pingTimer = setInterval(() => {
      if (this.socket && this.socket.readyState === WS_OPEN) {
        this.socket.send(
          JSON.stringify({ type: "ping", ts: new Date().toISOString() }),
        );
        this.startPongTimer();
      }
    }, this.pingIntervalMs);
  }

  private stopPingTimer(): void {
    if (this.pingTimer !== null) {
      clearInterval(this.pingTimer);
      this.pingTimer = null;
    }
  }

  /** Replace a socket whose ping went unanswered: it is half-open and delivers nothing. */
  private startPongTimer(): void {
    if (this.pongTimer !== null) return; // an earlier ping is still waiting for its pong
    this.pongTimer = setTimeout(() => {
      this.pongTimer = null;
      if (this.manuallyClosed || !this.socket) return;
      this.stopPingTimer();
      this.teardownSocket();
      this.scheduleReconnect();
    }, this.pongTimeoutMs);
  }

  private stopPongTimer(): void {
    if (this.pongTimer !== null) {
      clearTimeout(this.pongTimer);
      this.pongTimer = null;
    }
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private teardownSocket(): void {
    const existing = this.socket;
    if (!existing) return;
    this.socket = null;
    existing.onopen = null;
    existing.onmessage = null;
    existing.onerror = null;
    existing.onclose = null;
    closeSocketQuietly(existing);
  }

  private scheduleReconnect(): void {
    this.clearReconnectTimer();
    const delay = computeBackoffDelayMs(
      this.reconnectAttempt,
      this.initialReconnectDelayMs,
      this.maxReconnectDelayMs,
      this.jitterRatio,
    );
    this.reconnectAttempt += 1;
    this.setStatus("reconnecting");
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.manuallyClosed) {
        this.connect();
      }
    }, delay);
  }
}

/**
 * Close a socket without tripping the browser's "WebSocket is closed before the
 * connection is established" warning: React StrictMode mounts → unmounts →
 * remounts effects in dev, which used to close the /ws/events socket while it
 * was still CONNECTING. Defer that close until the handshake finishes.
 */
function closeSocketQuietly(socket: WebSocket): void {
  try {
    if (socket.readyState === 0 /* CONNECTING */) {
      socket.onopen = () => {
        try {
          socket.close();
        } catch {
          // ignore
        }
      };
      socket.onerror = () => {};
      return;
    }
    socket.close();
  } catch {
    // Ignore close errors on already-closed sockets.
  }
}
