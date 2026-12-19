/**
 * Optional observers of every settled GalaxiaApiClient request (the developer devtool's
 * request log). Listeners get plain facts only: method, path (query dropped by the recorder),
 * status and timing. No header, body or credential is ever passed. With no listener registered
 * this is a no-op, and a throwing listener never affects the request.
 */
export interface ApiRequestEvent {
  method: string;
  /** Request path as passed to the client (may include a query string). */
  path: string;
  /** HTTP status, or null when no response arrived. */
  status: number | null;
  /** Why no response arrived. */
  failure?: "network" | "aborted";
  /** Epoch ms when the request was sent. */
  startedAt: number;
  /** Time until the response headers (or the failure). */
  durationMs: number;
  /** The server marked the response as served to a developer mock sign-in session. */
  mockSession?: boolean;
}

export type ApiRequestListener = (event: ApiRequestEvent) => void;

const listeners = new Set<ApiRequestListener>();

/** Registers a listener; returns its unsubscribe function. */
export function addApiRequestListener(listener: ApiRequestListener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function notifyApiRequestListeners(event: ApiRequestEvent): void {
  if (listeners.size === 0) return;
  for (const listener of listeners) {
    try {
      listener(event);
    } catch {
      // Observers never break requests.
    }
  }
}
