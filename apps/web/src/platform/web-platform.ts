import {
  createIndexedDbSnapshotCache,
  type PlatformAdapter,
  type PlatformOS,
} from "@ton618/core";
import { createWebUpdaterBridge } from "./web-updater";

function detectBrowserOS(): PlatformOS {
  if (typeof navigator === "undefined") return "web";
  const ua = navigator.userAgent.toLowerCase();
  if (ua.includes("mac")) return "macos";
  if (ua.includes("win")) return "windows";
  if (ua.includes("linux")) return "linux";
  return "web";
}

function resolveApiBaseUrl(): string {
  const configured = import.meta.env.VITE_API_BASE_URL as string | undefined;
  if (configured && configured.trim().length > 0) {
    return configured.trim().replace(/\/+$/, "");
  }
  if (typeof window !== "undefined" && window.location?.origin) {
    return window.location.origin;
  }
  return "http://127.0.0.1:8618";
}

function resolveWsBaseUrl(): string {
  const configured = import.meta.env.VITE_WS_BASE_URL as string | undefined;
  if (configured && configured.trim().length > 0) {
    return configured.trim().replace(/\/+$/, "");
  }
  if (typeof window !== "undefined" && window.location?.host) {
    const protocol = window.location.protocol === "https:" ? "wss:" : "ws:";
    return `${protocol}//${window.location.host}`;
  }
  return "ws://127.0.0.1:8618";
}

export function createWebPlatformAdapter(): PlatformAdapter {
  const apiBaseUrl = resolveApiBaseUrl();
  const updater = createWebUpdaterBridge(apiBaseUrl);

  return {
    isDesktop: false,
    os: detectBrowserOS(),
    apiBaseUrl,
    wsBaseUrl: resolveWsBaseUrl(),
    updater,
    snapshotCache: createIndexedDbSnapshotCache(),
    openExternal(url: string): void {
      if (typeof window !== "undefined") {
        window.open(url, "_blank", "noopener,noreferrer");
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
