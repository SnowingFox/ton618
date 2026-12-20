import { getActiveWorkspaceId } from "../stores/workspace-store";
import { normalizeWsBaseUrl, withWsToken, withWsWorkspace } from "./ws-client";

/**
 * Build the authenticated WebSocket URL for an interactive device thread shell session
 * (`/ws/threads/{id}/shell`, TON-246). Reuses the same token + workspace query conventions as
 * Cloud Shell (`/ws/cloud/sandboxes/{id}/shell`).
 */
export function buildThreadShellWsUrl(
  wsBaseUrl: string,
  threadId: string,
  params?: Record<string, string | number | undefined>,
  getAuthToken?: () => string | null | undefined,
  getWorkspaceId: () => string | null | undefined = getActiveWorkspaceId,
): string {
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
  const path = `${base}/ws/threads/${encodeURIComponent(threadId)}/shell${query ? `?${query}` : ""}`;
  return withWsWorkspace(withWsToken(path, getAuthToken), getWorkspaceId);
}
