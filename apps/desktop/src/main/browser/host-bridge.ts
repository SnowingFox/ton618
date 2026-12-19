/**
 * Desktop <-> server bridge for the built-in browser.
 *
 * Main keeps a WebSocket open to `<server>/ws/browser-host` and registers as the browser
 * host. The server forwards `galaxia browser ...` requests `{id, op, tabId?, args}`; the bridge
 * runs them on the BrowserManager and answers `{id, ok, result}` or `{id, ok: false, error}`.
 * Tab list changes are pushed as `{type: "tabs", tabs}`. Reconnects with backoff.
 *
 * The host belongs to whoever the socket authenticates as (TON-135): `authorization()` is read
 * on every connect, so a rotated secret or a new sign-in takes effect on the next reconnect.
 */
import { hostname } from "node:os";
import { toBrowserError, type BrowserTabInfo } from "./types";

export interface BrowserHostExecutor {
  execute(op: string, tabId: string | undefined, args: unknown): Promise<unknown>;
  list(): BrowserTabInfo[];
}

export interface BrowserHostBridgeOptions {
  /** e.g. `ws://127.0.0.1:8618` (the `/ws/browser-host` path is appended). */
  wsBaseUrl: string;
  executor: BrowserHostExecutor;
  appVersion?: string;
  platform?: string;
  onStatus?: (status: { connected: boolean; error?: string }) => void;
  /**
   * `Authorization` header value for the host socket (e.g. `Bearer galaxia_ls_…`), read on every
   * connect; undefined sends none. The server decides whose browser this is from it.
   */
  authorization?: () => string | undefined;
  /** Test seam; defaults to the global WebSocket (Node's undici, which takes headers). */
  createSocket?: (url: string, headers: Record<string, string>) => WebSocket;
  log?: (message: string) => void;
}

const MIN_BACKOFF_MS = 500;
const MAX_BACKOFF_MS = 15_000;
/** The server replaced us with a newer host: do not fight it. */
const CLOSE_REPLACED = 4001;
const REPLACED_RETRY_MS = 60_000;

export function browserHostUrl(wsBaseUrl: string): string {
  const clean = wsBaseUrl.trim().replace(/\/+$/, "");
  return clean.endsWith("/ws/browser-host") ? clean : `${clean}/ws/browser-host`;
}

/** Next reconnect delay: doubles from MIN to MAX with ±20% jitter. */
export function nextBackoff(previousMs: number, random: () => number = Math.random): number {
  const base = previousMs <= 0 ? MIN_BACKOFF_MS : Math.min(previousMs * 2, MAX_BACKOFF_MS);
  const jitter = 1 + (random() * 0.4 - 0.2);
  return Math.round(Math.min(base * jitter, MAX_BACKOFF_MS));
}

type Request = { id?: unknown; op?: unknown; tabId?: unknown; args?: unknown; type?: unknown };

export class BrowserHostBridge {
  private socket: WebSocket | null = null;
  private timer: ReturnType<typeof setTimeout> | null = null;
  private backoffMs = 0;
  private stopped = true;
  private connected = false;
  private lastError: string | undefined;
  private readonly url: string;

  constructor(private readonly options: BrowserHostBridgeOptions) {
    this.url = browserHostUrl(options.wsBaseUrl);
  }

  get serverWsUrl(): string {
    return this.url;
  }

  status(): { connected: boolean; serverWsUrl: string; error?: string } {
    return { connected: this.connected, serverWsUrl: this.url, ...(this.lastError ? { error: this.lastError } : {}) };
  }

  start(): void {
    if (!this.stopped) return;
    this.stopped = false;
    this.connect();
  }

  stop(): void {
    this.stopped = true;
    if (this.timer) clearTimeout(this.timer);
    this.timer = null;
    const socket = this.socket;
    this.socket = null;
    if (socket) {
      try {
        socket.close(1000, "desktop app quitting");
      } catch {
        // Already closed.
      }
    }
    this.setConnected(false);
  }

  /** Push the current tab list (call whenever it changes). */
  pushTabs(tabs: BrowserTabInfo[]): void {
    this.send({ type: "tabs", tabs });
  }

  private log(message: string): void {
    this.options.log?.(message);
  }

  private setConnected(connected: boolean, error?: string): void {
    this.lastError = error;
    if (this.connected === connected && !error) return;
    this.connected = connected;
    this.options.onStatus?.({ connected, ...(error ? { error } : {}) });
  }

  private scheduleReconnect(delayMs?: number): void {
    if (this.stopped || this.timer) return;
    this.backoffMs = delayMs ?? nextBackoff(this.backoffMs);
    this.timer = setTimeout(() => {
      this.timer = null;
      this.connect();
    }, this.backoffMs);
  }

  private connect(): void {
    if (this.stopped) return;
    let socket: WebSocket;
    try {
      const authorization = this.options.authorization?.();
      const headers: Record<string, string> = authorization ? { Authorization: authorization } : {};
      socket = this.options.createSocket
        ? this.options.createSocket(this.url, headers)
        : // Node's WebSocket (undici) accepts `{ headers }` as its second argument.
          new (WebSocket as unknown as new (url: string, init: { headers: Record<string, string> }) => WebSocket)(
            this.url,
            { headers },
          );
    } catch (err) {
      this.setConnected(false, err instanceof Error ? err.message : String(err));
      this.scheduleReconnect();
      return;
    }
    this.socket = socket;

    socket.addEventListener("open", () => {
      if (this.socket !== socket) return;
      this.send({
        type: "hello",
        name: hostname() || "galaxia desktop",
        platform: this.options.platform ?? process.platform,
        version: this.options.appVersion,
        tabs: this.options.executor.list(),
      });
    });

    socket.addEventListener("message", (event) => {
      if (this.socket !== socket) return;
      const raw = typeof event.data === "string" ? event.data : String(event.data);
      let frame: Request;
      try {
        frame = JSON.parse(raw) as Request;
      } catch {
        return;
      }
      if (frame.type === "welcome") {
        this.backoffMs = 0;
        this.setConnected(true);
        this.log(`connected to ${this.url}`);
        return;
      }
      if (typeof frame.id === "string" && typeof frame.op === "string") {
        void this.handleRequest(frame.id, frame.op, typeof frame.tabId === "string" ? frame.tabId : undefined, frame.args);
      }
    });

    socket.addEventListener("close", (event) => {
      if (this.socket !== socket) return;
      this.socket = null;
      const replaced = event.code === CLOSE_REPLACED;
      this.setConnected(false, replaced ? "another galaxia desktop app took over the browser" : undefined);
      if (replaced) this.log("replaced by another browser host");
      this.scheduleReconnect(replaced ? REPLACED_RETRY_MS : undefined);
    });

    socket.addEventListener("error", () => {
      // `close` follows and schedules the reconnect.
      if (this.socket === socket) this.lastError = `cannot reach ${this.url}`;
    });
  }

  private async handleRequest(id: string, op: string, tabId: string | undefined, args: unknown): Promise<void> {
    try {
      const result = await this.options.executor.execute(op, tabId, args);
      this.send({ id, ok: true, result: result ?? null });
    } catch (err) {
      const { code, message } = toBrowserError(err);
      this.send({ id, ok: false, error: { code, message } });
    }
  }

  private send(frame: unknown): void {
    const socket = this.socket;
    if (!socket || socket.readyState !== 1 /* OPEN */) return;
    try {
      socket.send(JSON.stringify(frame));
    } catch (err) {
      this.log(`send failed: ${err instanceof Error ? err.message : String(err)}`);
    }
  }
}
