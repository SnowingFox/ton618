import type { AuthMe } from "../protocol/auth";
import type { ThreadDetail, TurnAttachment, TurnRecord } from "../protocol/targets";
import { getActiveWorkspaceId, getCsrfToken, useWorkspaceStore } from "../stores/workspace-store";
import { notifyApiRequestListeners } from "./request-listeners";

export interface Ton618ApiClientOptions {
  baseUrl: string;
  fetch?: typeof globalThis.fetch;
  headers?: Record<string, string>;
  getAuthToken?: () => string | null | undefined;
}

/**
 * Only inline `data:` URLs carry image bytes. A `blob:` URL (the composer's local preview) or a
 * server attachment URL (`/api/attachments/{id}`, `/api/threads/{id}/attachments/{attId}`, also
 * absolute) is a reference the server must resolve, never base64 (TON-87).
 */
export function isInlineAttachmentData(dataUrl: string | undefined | null): boolean {
  return typeof dataUrl === "string" && dataUrl.trim().startsWith("data:");
}

const ATTACHMENT_URL_RE =
  /\/api\/(?:attachments\/([^/?#]+)|threads\/[^/?#]+\/attachments\/[^/?#]+)(?:[?#].*)?$/;

/** The uploaded blob id an `/api/attachments/{id}` URL carries, if any. */
export function blobIdFromAttachmentUrl(dataUrl: string | undefined | null): string | undefined {
  if (typeof dataUrl !== "string") return undefined;
  const m = ATTACHMENT_URL_RE.exec(dataUrl.trim());
  if (!m || !m[1] || m[1] === "upload") return undefined;
  try {
    return decodeURIComponent(m[1]);
  } catch {
    return m[1];
  }
}

/**
 * Wire form of outgoing attachments: uploaded attachments travel as `blobId` only, and a
 * `blob:` or `/api/...` URL is never sent as `dataUrl` (the server would try to decode it as
 * base64). A compact `/api/threads/{id}/attachments/{attId}` URL is dropped and the attachment
 * keeps its `id`, which the server resolves within the thread. Inline `data:` URLs (CLI, older
 * clients, offline fallback) pass through unchanged.
 */
export function toWireAttachments(
  attachments: readonly TurnAttachment[] | undefined,
): TurnAttachment[] | undefined {
  if (!attachments) return undefined;
  return attachments.map((att) => {
    const dataUrl = att.dataUrl;
    if (dataUrl === undefined || isInlineAttachmentData(dataUrl)) return att;
    const { dataUrl: _dropped, ...rest } = att;
    const blobId = att.blobId || blobIdFromAttachmentUrl(dataUrl);
    return blobId ? { ...rest, blobId } : rest;
  });
}

/** Resolve relative `/api/...` attachment dataUrls against baseUrl in place. */
export function resolveAttachmentDataUrls(
  baseUrl: string,
  turns: TurnRecord[] | undefined,
  blocks: ThreadDetail["blocks"] | undefined,
): void {
  if (!baseUrl) return;
  const resolveList = (atts: TurnAttachment[] | undefined) => {
    if (!atts) return;
    for (const att of atts) {
      if (att.dataUrl && att.dataUrl.startsWith("/api/")) {
        att.dataUrl = `${baseUrl}${att.dataUrl}`;
      }
    }
  };
  if (turns) {
    for (const turn of turns) {
      resolveList(turn.attachments);
    }
  }
  if (blocks) {
    for (const blk of blocks) {
      if (blk.kind === "steer") {
        resolveList(blk.attachments);
      }
    }
  }
}

export class Ton618ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details?: unknown;
  /** Seconds the server asked us to wait before retrying (Retry-After on a 429/503). */
  readonly retryAfterSeconds?: number;

  constructor(
    message: string,
    options: { status: number; code?: string; details?: unknown; retryAfterSeconds?: number },
  ) {
    super(message);
    this.name = "Ton618ApiError";
    this.status = options.status;
    this.code = options.code ?? `http_${options.status}`;
    this.details = options.details;
    this.retryAfterSeconds = options.retryAfterSeconds;
  }
}

/**
 * True when the server has no such route (an older ton618-server), as opposed to a 404 for a missing
 * resource. The fallback for unknown `/api/*` routes answers with this exact message.
 */
export const isMissingEndpointError = (error: unknown): boolean =>
  error instanceof Ton618ApiError &&
  error.status === 404 &&
  (error.message === "endpoint not found" || /failed with status 404$/.test(error.message));

/** A Retry-After header (delta-seconds or an HTTP date) as whole seconds from now. */
export function parseRetryAfterSeconds(value: string | null | undefined): number | undefined {
  const trimmed = value?.trim();
  if (!trimmed) return undefined;
  if (/^\d+(\.\d+)?$/.test(trimmed)) return Math.ceil(Number(trimmed));
  const at = Date.parse(trimmed);
  if (Number.isFinite(at)) return Math.max(0, Math.ceil((at - Date.now()) / 1000));
  return undefined;
}

/** At most this much of a non-JSON body is kept on an error, enough to see what answered. */
const ERROR_BODY_SNIPPET = 512;

export interface RequestOptions {
  method?: "GET" | "HEAD" | "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  query?: Record<string, string | number | boolean | undefined | null>;
  signal?: AbortSignal;
  /** Extra request headers (e.g. Idempotency-Key). */
  headers?: Record<string, string>;
  /** Internal: this is the one retry after a csrf_rejected (never retried again). */
  csrfRetried?: boolean;
}

/** Strips explicit `this:` annotations from prototype method maps merged into Ton618ApiClient. */
export type StripThis<T> = {
  [K in keyof T]: T[K] extends (...args: never[]) => unknown ? OmitThisParameter<T[K]> : T[K];
};

export function normalizeBaseUrl(baseUrl: string): string {
  return baseUrl.replace(/\/+$/, "");
}

export function enc(segment: string): string {
  return encodeURIComponent(segment);
}

export function asArray<T>(value: unknown): T[] {
  if (Array.isArray(value)) {
    return value as T[];
  }
  if (
    value !== null &&
    typeof value === "object" &&
    "items" in value &&
    Array.isArray((value as { items: unknown }).items)
  ) {
    return (value as { items: T[] }).items;
  }
  return [];
}

const PICTURE_ADDRESS_RE = /"(\/api\/pictures\/[0-9a-f]{32}\.(?:png|jpg))"/g;

/**
 * The server names pictures of people and organizations by a path of its own (TON-622). The desktop app runs from the disk,
 * so there they need the whole address. Text that somebody wrote can't match: a quote in it is escaped.
 */
export function withPictureAddresses(json: string, baseUrl: string): string {
  return baseUrl && json.includes("/api/pictures/") ? json.replace(PICTURE_ADDRESS_RE, (_, path: string) => `"${baseUrl}${path}"`) : json;
}

export class Ton618ApiTransport {
  readonly baseUrl: string;
  /** @internal */
  readonly fetchImpl: typeof globalThis.fetch;
  /** @internal */
  readonly defaultHeaders: Record<string, string>;
  /** @internal */
  readonly getAuthToken?: () => string | null | undefined;

  constructor(options: Ton618ApiClientOptions) {
    this.baseUrl = normalizeBaseUrl(options.baseUrl);
    this.fetchImpl = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.defaultHeaders = options.headers ?? {};
    this.getAuthToken = options.getAuthToken;
  }

  /** @internal */
  buildUrl(
    path: string,
    query?: Record<string, string | number | boolean | undefined | null>,
  ): string {
    const normalizedPath = path.startsWith("/") ? path : `/${path}`;
    const url = `${this.baseUrl}${normalizedPath}`;
    if (!query) {
      return url;
    }
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(query)) {
      if (value !== undefined && value !== null && value !== "") {
        params.set(key, String(value));
      }
    }
    const qs = params.toString();
    return qs ? `${url}?${qs}` : url;
  }

  /**
   * GET a binary endpoint with the usual auth headers; throws Ton618ApiError on failure.
   * @internal
   */
  async requestRaw(path: string): Promise<Response> {
    const headers: Record<string, string> = { ...this.defaultHeaders };
    const token = this.getAuthToken?.();
    if (token) headers.Authorization = `Bearer ${token}`;
    const activeWorkspaceId = getActiveWorkspaceId();
    if (activeWorkspaceId) headers["X-Workspace-ID"] = activeWorkspaceId;
    const response = await this.fetchImpl(this.buildUrl(path), { method: "GET", headers });
    if (!response.ok) {
      let message = `GET ${path} failed with status ${response.status}`;
      let code: string | undefined;
      try {
        const parsed = JSON.parse(await response.text()) as Record<string, unknown>;
        if (typeof parsed.message === "string") message = parsed.message;
        else if (typeof parsed.error === "string") message = parsed.error;
        if (typeof parsed.code === "string") code = parsed.code;
      } catch {
        // not JSON
      }
      throw new Ton618ApiError(message, { status: response.status, code });
    }
    return response;
  }

  /** @internal */
  async request<T>(path: string, options: RequestOptions = {}): Promise<T> {
    const method = options.method ?? "GET";
    const headers: Record<string, string> = {
      Accept: "application/json",
      ...this.defaultHeaders,
      ...options.headers,
    };

    const token = this.getAuthToken?.();
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }

    const { activeWorkspaceId, scopeRevision } = useWorkspaceStore.getState();
    if (activeWorkspaceId) {
      headers["X-Workspace-ID"] = activeWorkspaceId;
    }

    if (method !== "GET" && method !== "HEAD") {
      const csrfToken = getCsrfToken();
      if (csrfToken) {
        headers["X-Ton618-CSRF"] = csrfToken;
      }
    }

    let bodyStr: string | undefined;
    if (method !== "GET" && method !== "HEAD") {
      // Every mutation is JSON, even bodiless ones (POST /codex/device, DELETE …): the server's
      // CSRF guard refuses browser mutations without a JSON Content-Type, and proxies such as
      // the Cloudflare tunnel can make an empty body look like a typeless one.
      headers["Content-Type"] = "application/json";
    }
    if (options.body !== undefined) {
      headers["Content-Type"] = "application/json";
      bodyStr = JSON.stringify(options.body);
    }

    const startedAt = Date.now();
    let response: Response;
    try {
      response = await this.fetchImpl(this.buildUrl(path, options.query), {
        method,
        headers,
        body: bodyStr,
        signal: options.signal,
      });
    } catch (error) {
      notifyApiRequestListeners({
        method,
        path,
        status: null,
        failure: options.signal?.aborted ? "aborted" : "network",
        startedAt,
        durationMs: Date.now() - startedAt,
      });
      throw error;
    }
    notifyApiRequestListeners({
      method,
      path,
      status: response.status,
      startedAt,
      durationMs: Date.now() - startedAt,
      mockSession: response.headers?.get?.("X-Ton618-Mock-Session") === "1",
    });

    if (!response.ok) {
      let code: string | undefined;
      let message = `${method} ${path} failed with status ${response.status}`;
      let details: unknown;
      let retryAfterSeconds = parseRetryAfterSeconds(response.headers?.get?.("Retry-After"));
      let text = "";
      try {
        text = await response.text();
      } catch {
        // Body unreadable; keep the status message.
      }
      if (text) {
        let parsed: Record<string, unknown> | undefined;
        try {
          parsed = JSON.parse(text) as Record<string, unknown>;
        } catch {
          // A proxy's plain-text 502/504 or an HTML error page: keep a snippet so the failure
          // can be diagnosed instead of dropping it (TON-38).
          details = text.trim().slice(0, ERROR_BODY_SNIPPET) || undefined;
        }
        if (parsed && typeof parsed === "object") {
          details = parsed;
          if (typeof parsed.code === "string") {
            code = parsed.code;
          }
          if (typeof parsed.error === "string") {
            message = parsed.error;
          } else if (typeof parsed.message === "string") {
            message = parsed.message;
          }
          const fromBody = parsed.retryAfterSeconds;
          if (
            retryAfterSeconds === undefined &&
            typeof fromBody === "number" &&
            Number.isFinite(fromBody) &&
            fromBody >= 0
          ) {
            retryAfterSeconds = Math.ceil(fromBody);
          }
        }
      }
      // The session's CSRF token is stale (a deploy that changed the CSRF key, or a rotated
      // session): fetch a fresh one from /api/auth/me and retry the mutation once (TON-118).
      if (
        response.status === 403 &&
        code === "csrf_rejected" &&
        method !== "GET" &&
        method !== "HEAD" &&
        !options.csrfRetried &&
        // A retry would otherwise send the old mutation with a new workspace header.
        scopeRevision === useWorkspaceStore.getState().scopeRevision &&
        (await this.refreshCsrfToken(scopeRevision, options.signal)) &&
        scopeRevision === useWorkspaceStore.getState().scopeRevision
      ) {
        return this.request<T>(path, { ...options, csrfRetried: true });
      }
      throw new Ton618ApiError(message, {
        status: response.status,
        code,
        details,
        retryAfterSeconds,
      });
    }

    if (response.status === 204) {
      return undefined as T;
    }

    const text = await response.text();
    if (!text) {
      return undefined as T;
    }
    try {
      return JSON.parse(withPictureAddresses(text, this.baseUrl)) as T;
    } catch {
      // A 2xx that isn't JSON (an HTML fallback page behind a proxy) used to escape as a raw
      // SyntaxError, past every `instanceof Ton618ApiError` handler (TON-38).
      throw new Ton618ApiError(
        `${method} ${path} returned a non-JSON response (status ${response.status})`,
        {
          status: response.status,
          code: "invalid_json",
          details: text.trim().slice(0, ERROR_BODY_SNIPPET),
        },
      );
    }
  }

  /**
   * Re-read the session's CSRF token from /api/auth/me into the workspace store. True when a
   * different token was stored (worth retrying a refused mutation with it).
   */
  private async refreshCsrfToken(scopeRevision: number, signal?: AbortSignal): Promise<boolean> {
    const before = getCsrfToken();
    try {
      const me = await this.request<AuthMe>("/api/auth/me", { signal });
      const next = me?.csrfToken?.trim();
      if (!next || next === before || scopeRevision !== useWorkspaceStore.getState().scopeRevision) return false;
      useWorkspaceStore.getState().setCsrfToken(next);
      return true;
    } catch {
      return false;
    }
  }
}
