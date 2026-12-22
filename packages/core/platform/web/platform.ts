import { safeHttpUrl } from "../external-url";
import { createIndexedDbSnapshotCache } from "../snapshot-cache";
import type { PlatformAdapter, PlatformOS } from "../types";
import { createWebUpdaterBridge } from "./updater";

/**
 * The browser PlatformAdapter, shared by every web host of the app: the Vite SPA (apps/web)
 * and the Next.js site (apps/site), which mounts the same app under its own routes.
 *
 * API and WebSocket URLs default to the page's own origin, so the app works behind any host
 * that routes /api, /ws and /gateway to ton618-server on the same domain (the Vite proxy in
 * dev, Next rewrites, or a tunnel/ingress in production). Set an explicit base only to talk
 * to a server on another origin.
 */
export interface WebPlatformOptions {
  /** HTTP origin of ton618-server; defaults to the page origin. */
  apiBaseUrl?: string;
  /** ws(s) origin of ton618-server; defaults to the page origin with ws(s)://. */
  wsBaseUrl?: string;
  /** The host's ad route (core/ads/gravity-ad-handler); unset means no ads. */
  adEndpoint?: string;
}

function detectBrowserOS(): PlatformOS {
  if (typeof navigator === "undefined") return "web";
  const ua = navigator.userAgent.toLowerCase();
  if (ua.includes("mac")) return "macos";
  if (ua.includes("win")) return "windows";
  if (ua.includes("linux")) return "linux";
  return "web";
}

function resolveApiBaseUrl(configured?: string): string {
  if (configured && configured.trim().length > 0) {
    return configured.trim().replace(/\/+$/, "");
  }
  if (typeof window !== "undefined" && window.location?.origin) {
    return window.location.origin;
  }
  return "http://127.0.0.1:8618";
}

function resolveWsBaseUrl(configured?: string): string {
  if (configured && configured.trim().length > 0) {
    return configured.trim().replace(/\/+$/, "");
  }
  if (typeof window !== "undefined" && window.location?.host) {
    const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
    return `${protocol}//${window.location.host}`;
  }
  return "ws://127.0.0.1:8618";
}

export function createWebPlatformAdapter(options: WebPlatformOptions = {}): PlatformAdapter {
  const apiBaseUrl = resolveApiBaseUrl(options.apiBaseUrl);
  const updater = createWebUpdaterBridge(apiBaseUrl);

  return {
    isDesktop: false,
    os: detectBrowserOS(),
    apiBaseUrl,
    wsBaseUrl: resolveWsBaseUrl(options.wsBaseUrl),
    updater,
    snapshotCache: createIndexedDbSnapshotCache(),
    adEndpoint: options.adEndpoint || undefined,
    openExternal(url: string): void {
      const safe = safeHttpUrl(url);
      if (safe && typeof window !== "undefined") {
        window.open(safe, "_blank", "noopener,noreferrer");
      }
    },
    notify(options): void {
      if (
        typeof window === "undefined" ||
        typeof Notification === "undefined"
      ) {
        return;
      }
      if (Notification.permission === "granted") {
        new Notification(options.title, {
          body: options.body,
          silent: options.silent,
        });
      }
    },
  };
}
