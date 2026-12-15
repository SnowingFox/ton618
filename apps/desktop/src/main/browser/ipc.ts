/**
 * IPC between the renderer's browser tab UI and the BrowserManager.
 */
import { BrowserWindow, ipcMain } from "electron";
import { trustedHandle, trustedOn } from "../ipc-guard";
import {
  IPC_CHANNELS,
  type BrowserViewPlacement,
  type DesktopBrowserHostStatus,
  type DesktopBrowserTab,
} from "../../shared/ipc-types";
import type { BrowserHostBridge } from "./host-bridge";
import type { BrowserManager } from "./manager";
import { toBrowserError } from "./types";

function str(value: unknown): string {
  return typeof value === "string" ? value : "";
}

function finite(n: unknown): number | null {
  return typeof n === "number" && Number.isFinite(n) ? n : null;
}

/** Validate an untrusted placement payload from the renderer. */
export function parsePlacement(payload: unknown): BrowserViewPlacement | null {
  if (!payload || typeof payload !== "object") return null;
  const p = payload as Record<string, unknown>;
  const tabId = typeof p.tabId === "string" && p.tabId ? p.tabId : null;
  const visible = p.visible === true;
  let bounds: BrowserViewPlacement["bounds"];
  if (p.bounds && typeof p.bounds === "object") {
    const b = p.bounds as Record<string, unknown>;
    const x = finite(b.x);
    const y = finite(b.y);
    const width = finite(b.width);
    const height = finite(b.height);
    if (x !== null && y !== null && width !== null && height !== null) {
      bounds = { x, y, width: Math.max(0, width), height: Math.max(0, height) };
    }
  }
  return { tabId, visible, ...(bounds ? { bounds } : {}) };
}

/** Throw a plain Error so the renderer sees the message (codes do not cross IPC). */
async function guard<T>(fn: () => T | Promise<T>): Promise<T> {
  try {
    return await fn();
  } catch (err) {
    throw new Error(toBrowserError(err).message);
  }
}

export function registerBrowserIpc(manager: BrowserManager, bridge: BrowserHostBridge): () => void {
  trustedHandle(IPC_CHANNELS.BROWSER_LIST_TABS, async (): Promise<DesktopBrowserTab[]> => manager.list());

  trustedHandle(IPC_CHANNELS.BROWSER_OPEN_TAB, (_event, input: unknown): Promise<DesktopBrowserTab> =>
    guard(async () => {
      const i = input && typeof input === "object" ? (input as Record<string, unknown>) : {};
      // The address bar does not wait for the page; progress arrives through tab events.
      const tab = await manager.open({ threadId: str(i.threadId) || undefined, url: str(i.url) || undefined, wait: false });
      return tab;
    }),
  );

  trustedHandle(IPC_CHANNELS.BROWSER_NAVIGATE, (_event, tabId: unknown, url: unknown) =>
    guard(() => manager.navigate(str(tabId), str(url))),
  );

  trustedHandle(IPC_CHANNELS.BROWSER_NAV, (_event, tabId: unknown, action: unknown) =>
    guard(() => manager.nav(str(tabId), str(action))),
  );

  trustedHandle(IPC_CHANNELS.BROWSER_CLOSE_TAB, (_event, tabId: unknown) =>
    guard(() => {
      manager.close(str(tabId));
    }),
  );

  trustedHandle(IPC_CHANNELS.BROWSER_HOST_STATUS, async (): Promise<DesktopBrowserHostStatus> => bridge.status());

  trustedOn(IPC_CHANNELS.BROWSER_PLACE, (event, payload: unknown) => {
    const placement = parsePlacement(payload);
    const win = BrowserWindow.fromWebContents(event.sender);
    if (!placement || !win) return;
    manager.place(win, placement);
  });

  return () => {
    ipcMain.removeHandler(IPC_CHANNELS.BROWSER_LIST_TABS);
    ipcMain.removeHandler(IPC_CHANNELS.BROWSER_OPEN_TAB);
    ipcMain.removeHandler(IPC_CHANNELS.BROWSER_NAVIGATE);
    ipcMain.removeHandler(IPC_CHANNELS.BROWSER_NAV);
    ipcMain.removeHandler(IPC_CHANNELS.BROWSER_CLOSE_TAB);
    ipcMain.removeHandler(IPC_CHANNELS.BROWSER_HOST_STATUS);
    ipcMain.removeAllListeners(IPC_CHANNELS.BROWSER_PLACE);
  };
}

/** Send the tab list to every renderer window. */
export function broadcastTabsToRenderers(tabs: DesktopBrowserTab[]): void {
  for (const win of BrowserWindow.getAllWindows()) {
    if (!win.isDestroyed()) win.webContents.send(IPC_CHANNELS.BROWSER_TABS, tabs);
  }
}
