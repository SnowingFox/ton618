import {
  app,
  BrowserWindow,
  dialog,
  ipcMain,
  Notification,
  shell,
} from "electron";
import { trustedHandle, trustedOn } from "./ipc-guard";
import { isSameServer } from "./security";
import type {
  LocalAuthProbeResult,
  LocalDiscoveryResult,
  PlatformDesktopConnection,
} from "@galaxia/core";
import {
  IPC_CHANNELS,
  normalizePlatformOS,
  type ChromeReportPayload,
  type DaemonStatus,
  type DesktopAuthChangedPayload,
  type DesktopEnrollRelayResult,
  type DesktopSignOutResult,
  type DesktopRuntimeConfig,
  type DesktopSetConnectionInput,
  type NotificationPayload,
  type ServerStatus,
} from "../shared/ipc-types";
import type { AuthManager } from "./auth-manager";
import type { DaemonManager } from "./daemon-manager";
import { probeLocalAuth, scanLocalSkillsAndMCP } from "./local-probe";
import type { ServerManager } from "./server-manager";
import { DESKTOP_PROFILE } from "../shared/profile";

const FALLBACK_DARK_BG = "#121214";
const FALLBACK_LIGHT_BG = "#f4f4f6";
const HEX_COLOR_RE = /^#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i;
const RGB_COLOR_RE =
  /^rgba?\(\s*(\d{1,3})\s*[,\s]\s*(\d{1,3})\s*[,\s]\s*(\d{1,3})(?:\s*[,/]\s*[\d.]+)?\s*\)$/i;

function clampByte(n: number): number {
  return Math.max(0, Math.min(255, Math.round(n)));
}

function toHexByte(n: number): string {
  return clampByte(n).toString(16).padStart(2, "0");
}

/**
 * Convert a CSS hex or rgb()/rgba() string to a 6-digit hex color accepted by
 * Electron's `setBackgroundColor` / `setTitleBarOverlay`, falling back cleanly
 * if the renderer passed an unsupported syntax (e.g. `oklch(...)`).
 */
export function resolveElectronHexColor(bg: string, isDark: boolean): string {
  const trimmed = typeof bg === "string" ? bg.trim() : "";
  if (HEX_COLOR_RE.test(trimmed)) {
    return trimmed;
  }
  const rgbMatch = RGB_COLOR_RE.exec(trimmed);
  if (rgbMatch) {
    const r = Number(rgbMatch[1]);
    const g = Number(rgbMatch[2]);
    const b = Number(rgbMatch[3]);
    return `#${toHexByte(r)}${toHexByte(g)}${toHexByte(b)}`;
  }
  return isDark ? FALLBACK_DARK_BG : FALLBACK_LIGHT_BG;
}

export function isSafeExternalUrl(rawUrl: string): boolean {
  try {
    const { protocol } = new URL(rawUrl);
    return protocol === "http:" || protocol === "https:";
  } catch {
    return false;
  }
}

export async function openExternalSafely(rawUrl: string): Promise<void> {
  if (typeof rawUrl !== "string" || !isSafeExternalUrl(rawUrl)) {
    console.warn(`[galaxia:security] blocked openExternal for disallowed URL`);
    return;
  }
  await shell.openExternal(rawUrl);
}

export interface RegisterIpcHandlersDeps {
  serverManager: ServerManager;
  daemonManager: DaemonManager;
  authManager: AuthManager;
  getMainWindow: () => BrowserWindow | null;
}

export function registerIpcHandlers({
  serverManager,
  daemonManager,
  authManager,
  getMainWindow,
}: RegisterIpcHandlersDeps): () => void {
  const unsubDaemonStatus = daemonManager.onStatus((status) => {
    for (const win of BrowserWindow.getAllWindows()) {
      if (!win.isDestroyed()) {
        win.webContents.send(IPC_CHANNELS.DAEMON_STATUS, status);
      }
    }
  });

  const handleAuthChanged = () => {
    const payload: DesktopAuthChangedPayload = {
      connection: authManager.getConnection(),
      apiBaseUrl: authManager.activeApiBaseUrl(serverManager.apiBaseUrl),
      wsBaseUrl: authManager.activeWsBaseUrl(serverManager.wsBaseUrl),
    };
    for (const win of BrowserWindow.getAllWindows()) {
      if (!win.isDestroyed()) {
        win.webContents.send(IPC_CHANNELS.AUTH_CHANGED, payload);
      }
    }
  };
  authManager.on("auth-changed", handleAuthChanged);

  // Synchronous runtime config lookup so sandboxed preload initializes with zero flash.
  trustedOn(IPC_CHANNELS.RUNTIME_CONFIG_GET, (event) => {
    const config: DesktopRuntimeConfig = {
      apiBaseUrl: authManager.activeApiBaseUrl(serverManager.apiBaseUrl),
      wsBaseUrl: authManager.activeWsBaseUrl(serverManager.wsBaseUrl),
      platform: normalizePlatformOS(process.platform),
      appVersion: app.getVersion(),
      isPackaged: app.isPackaged,
      serverManaged: serverManager.isManaged(),
      daemonStatus: daemonManager.getStatus(),
      productName: DESKTOP_PROFILE.productName,
      serverName: DESKTOP_PROFILE.serverName,
      serverUrl: DESKTOP_PROFILE.serverUrl,
    };
    event.returnValue = config;
  });

  trustedHandle(
    IPC_CHANNELS.PICK_DIRECTORY,
    async (event, defaultPath?: unknown): Promise<string | null> => {
      const win =
        BrowserWindow.fromWebContents(event.sender) ?? getMainWindow();
      const safeDefault =
        typeof defaultPath === "string" && defaultPath.trim().length > 0
          ? defaultPath.trim()
          : undefined;
      const options: Electron.OpenDialogOptions = {
        properties: ["openDirectory", "createDirectory"],
        ...(safeDefault ? { defaultPath: safeDefault } : {}),
      };
      const result = win
        ? await dialog.showOpenDialog(win, options)
        : await dialog.showOpenDialog(options);

      if (result.canceled || result.filePaths.length === 0) {
        return null;
      }
      return result.filePaths[0] ?? null;
    },
  );

  // TON-194: several folders for one project. The order is the order macOS returns them in;
  // the renderer keeps it and caps the list at the project limit.
  trustedHandle(
    IPC_CHANNELS.PICK_DIRECTORIES,
    async (event, defaultPath?: unknown): Promise<string[]> => {
      const win =
        BrowserWindow.fromWebContents(event.sender) ?? getMainWindow();
      const safeDefault =
        typeof defaultPath === "string" && defaultPath.trim().length > 0
          ? defaultPath.trim()
          : undefined;
      const options: Electron.OpenDialogOptions = {
        properties: ["openDirectory", "multiSelections", "createDirectory"],
        buttonLabel: "Add folders",
        ...(safeDefault ? { defaultPath: safeDefault } : {}),
      };
      const result = win
        ? await dialog.showOpenDialog(win, options)
        : await dialog.showOpenDialog(options);
      if (result.canceled) return [];
      return result.filePaths.filter((p) => typeof p === "string" && p.length > 0);
    },
  );

  trustedHandle(
    IPC_CHANNELS.OPEN_EXTERNAL,
    async (_event, url: unknown): Promise<void> => {
      if (typeof url !== "string") return;
      await openExternalSafely(url);
    },
  );

  trustedHandle(
    IPC_CHANNELS.NOTIFY,
    async (event, payload: unknown): Promise<void> => {
      if (!Notification.isSupported()) return;
      if (!payload || typeof payload !== "object") return;
      const { title, body } = payload as Partial<NotificationPayload>;
      if (typeof title !== "string" || !title.trim()) return;

      const notification = new Notification({
        title: title.trim(),
        body: typeof body === "string" ? body : "",
      });
      const senderWindow =
        BrowserWindow.fromWebContents(event.sender) ?? getMainWindow();
      // Electron 42+ uses UNNotification on macOS, which needs a properly signed app; ad-hoc
      // builds may get a "failed" event instead of a banner.
      notification.on("failed", (_e, error) => {
        console.warn(`[galaxia:notify] notification failed: ${error}`);
      });
      notification.on("click", () => {
        if (senderWindow && !senderWindow.isDestroyed()) {
          if (senderWindow.isMinimized()) senderWindow.restore();
          senderWindow.show();
          senderWindow.focus();
        }
      });
      notification.show();
    },
  );

  trustedOn(IPC_CHANNELS.REPORT_CHROME, (event, payload: unknown) => {
    if (!payload || typeof payload !== "object") return;
    const { bg, isDark } = payload as Partial<ChromeReportPayload>;
    const win = BrowserWindow.fromWebContents(event.sender) ?? getMainWindow();
    if (!win || win.isDestroyed()) return;

    const dark = isDark === true;
    const hexBg = resolveElectronHexColor(typeof bg === "string" ? bg : "", dark);
    try {
      win.setBackgroundColor(hexBg);
    } catch {
      // Ignore invalid color errors on unsupported platforms
    }

    if (process.platform !== "darwin") {
      try {
        win.setTitleBarOverlay({
          color: hexBg,
          symbolColor: dark ? "#f4f4f5" : "#18181b",
          height: 40,
        });
      } catch {
        // setTitleBarOverlay is only available when titleBarOverlay is enabled
      }
    }
  });

  trustedOn(IPC_CHANNELS.WINDOW_CLOSE, (event) => {
    const win = BrowserWindow.fromWebContents(event.sender);
    if (win && !win.isDestroyed()) {
      win.close();
    }
  });

  trustedHandle(
    IPC_CHANNELS.DAEMON_GET_STATUS,
    async (): Promise<DaemonStatus> => daemonManager.getStatus(),
  );

  // The daemon runs agent jobs for whatever server it connects to, so the renderer may only
  // (re)start it against the server the app is already using, never an arbitrary URL.
  trustedHandle(
    IPC_CHANNELS.DAEMON_START,
    async (_event, serverWsUrl?: unknown): Promise<DaemonStatus> => {
      if (serverWsUrl !== undefined && serverWsUrl !== null && serverWsUrl !== "") {
        const allowed = [
          serverManager.wsBaseUrl,
          authManager.activeWsBaseUrl(serverManager.wsBaseUrl),
        ];
        if (typeof serverWsUrl !== "string" || !isSameServer(serverWsUrl, allowed)) {
          throw new Error("The daemon can only connect to the server this app uses");
        }
      }
      return daemonManager.start(
        typeof serverWsUrl === "string" && serverWsUrl ? serverWsUrl : undefined,
      );
    },
  );

  trustedHandle(
    IPC_CHANNELS.DAEMON_STOP,
    async (): Promise<DaemonStatus> => daemonManager.stop(),
  );

  trustedHandle(
    IPC_CHANNELS.SERVER_GET_STATUS,
    async (): Promise<ServerStatus> => serverManager.getStatus(),
  );

  trustedHandle(
    IPC_CHANNELS.SERVER_RESTART,
    async (): Promise<void> => serverManager.restart(),
  );

  trustedHandle(
    IPC_CHANNELS.LOCAL_PROBE_AUTH,
    async (): Promise<LocalAuthProbeResult> => probeLocalAuth(),
  );

  trustedHandle(
    IPC_CHANNELS.LOCAL_SCAN_SKILLS_MCP,
    async (): Promise<LocalDiscoveryResult> => scanLocalSkillsAndMCP(),
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_GET_CONNECTION,
    async (): Promise<PlatformDesktopConnection> => authManager.getConnection(),
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_SET_CONNECTION,
    async (_event, input: unknown): Promise<void> => {
      if (!input || typeof input !== "object") {
        throw new Error("Connection settings object is required");
      }
      const { mode, remoteUrl } = input as Partial<DesktopSetConnectionInput>;
      if (mode !== "local" && mode !== "remote") {
        throw new Error('mode must be "local" or "remote"');
      }
      if (remoteUrl !== undefined && typeof remoteUrl !== "string") {
        throw new Error("remoteUrl must be a string");
      }
      await authManager.setConnection({ mode, remoteUrl });
    },
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_START_BROWSER_SIGNIN,
    async (): Promise<void> => authManager.startBrowserSignIn(),
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_BEGIN_INAPP_SIGNIN,
    async (): Promise<string> => authManager.beginInAppSignIn(),
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_COMPLETE_INAPP_SIGNIN,
    async (_event, callbackUrl: unknown): Promise<{ ok: boolean; error?: string }> => {
      const res = await authManager.completeInAppSignIn(typeof callbackUrl === "string" ? callbackUrl : "");
      return res.ok ? { ok: true } : { ok: false, error: res.error ?? "Sign-in failed" };
    },
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_SIGN_OUT,
    async (): Promise<DesktopSignOutResult> => authManager.signOut(),
  );

  trustedHandle(
    IPC_CHANNELS.AUTH_ENROLL_RELAY,
    async (): Promise<DesktopEnrollRelayResult> => authManager.enrollRelay(),
  );

  trustedHandle(IPC_CHANNELS.AUTH_DECLINE_ENROLL, async (): Promise<void> => {
    authManager.declineEnroll();
  });

  return () => {
    unsubDaemonStatus();
    authManager.off("auth-changed", handleAuthChanged);
    ipcMain.removeAllListeners(IPC_CHANNELS.RUNTIME_CONFIG_GET);
    ipcMain.removeAllListeners(IPC_CHANNELS.REPORT_CHROME);
    ipcMain.removeAllListeners(IPC_CHANNELS.WINDOW_CLOSE);
    ipcMain.removeHandler(IPC_CHANNELS.PICK_DIRECTORY);
    ipcMain.removeHandler(IPC_CHANNELS.PICK_DIRECTORIES);
    ipcMain.removeHandler(IPC_CHANNELS.OPEN_EXTERNAL);
    ipcMain.removeHandler(IPC_CHANNELS.NOTIFY);
    ipcMain.removeHandler(IPC_CHANNELS.DAEMON_GET_STATUS);
    ipcMain.removeHandler(IPC_CHANNELS.DAEMON_START);
    ipcMain.removeHandler(IPC_CHANNELS.DAEMON_STOP);
    ipcMain.removeHandler(IPC_CHANNELS.SERVER_GET_STATUS);
    ipcMain.removeHandler(IPC_CHANNELS.SERVER_RESTART);
    ipcMain.removeHandler(IPC_CHANNELS.LOCAL_PROBE_AUTH);
    ipcMain.removeHandler(IPC_CHANNELS.LOCAL_SCAN_SKILLS_MCP);
    ipcMain.removeHandler(IPC_CHANNELS.AUTH_GET_CONNECTION);
    ipcMain.removeHandler(IPC_CHANNELS.AUTH_SET_CONNECTION);
    ipcMain.removeHandler(IPC_CHANNELS.AUTH_START_BROWSER_SIGNIN);
    ipcMain.removeHandler(IPC_CHANNELS.AUTH_SIGN_OUT);
    ipcMain.removeHandler(IPC_CHANNELS.AUTH_ENROLL_RELAY);
    ipcMain.removeHandler(IPC_CHANNELS.AUTH_DECLINE_ENROLL);
  };
}
