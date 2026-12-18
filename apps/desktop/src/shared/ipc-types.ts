import type {
  LocalAuthProbeResult,
  LocalDiscoveryResult,
  PlatformDesktopConnection,
} from "@ton618/core";

export type DesktopPlatformOS = "macos" | "windows" | "linux" | "unknown";

export interface DesktopSetConnectionInput {
  mode: "local" | "remote";
  remoteUrl?: string;
}

export interface DesktopEnrollRelayResult {
  ok: boolean;
  nodeId?: string;
  error?: string;
}

/** desktopAuth.signOut(): revoked is true only when the server confirmed the session ended. */
export interface DesktopSignOutResult {
  revoked: boolean;
  error?: string;
}

export interface DesktopAuthChangedPayload {
  connection: PlatformDesktopConnection;
  apiBaseUrl: string;
  wsBaseUrl: string;
}

export interface DaemonStatus {
  running: boolean;
  connected: boolean;
  nodeId?: string;
  version?: string;
  pid?: number;
  serverWsUrl?: string;
  binaryFound?: boolean;
  error?: string;
}

export interface ServerStatus {
  running: boolean;
  url: string;
  managed: boolean;
  pid?: number;
  error?: string;
}

export interface UpdaterPreferences {
  automaticUpdates: boolean;
}

export type DesktopUpdateStatus =
  | { state: "idle" }
  | { state: "checking"; userInitiated?: boolean }
  | {
      state: "available";
      version: string;
      releaseUrl?: string;
      releaseNotes?: string;
      publishedAt?: string;
      manualOnly?: boolean;
      userInitiated?: boolean;
    }
  | {
      state: "not-available";
      currentVersion?: string;
      latestVersion?: string;
      checkedAt?: string;
      userInitiated?: boolean;
    }
  | {
      state: "downloading";
      version: string;
      percent: number;
      releaseUrl?: string;
      releaseNotes?: string;
    }
  | {
      state: "downloaded";
      version: string;
      releaseUrl?: string;
      releaseNotes?: string;
      installing?: boolean;
    }
  | {
      state: "error";
      message: string;
      version?: string;
      userInitiated?: boolean;
    };

export type ManualUpdateCheckResult =
  | {
      ok: true;
      currentVersion: string;
      latestVersion: string;
      available: boolean;
      releaseUrl?: string;
      releaseNotes?: string;
      manualOnly?: boolean;
    }
  | {
      ok: false;
      error: string;
    };

export interface DesktopRuntimeConfig {
  apiBaseUrl: string;
  wsBaseUrl: string;
  platform: DesktopPlatformOS;
  appVersion: string;
  isPackaged: boolean;
  serverManaged: boolean;
  daemonStatus: DaemonStatus;
  /** Build profile names (TON-190): the app's name and its default server's. */
  productName?: string;
  serverName?: string;
  serverUrl?: string;
}

export type DesktopShortcutAction =
  | "new-tab"
  | "close-tab"
  | "new-thread"
  | "settings"
  | "command-palette"
  | `switch-tab:${number}`;

export interface NotificationPayload {
  title: string;
  body: string;
}

export interface ChromeReportPayload {
  bg: string;
  isDark: boolean;
}

/** Where the renderer's browser placeholder sits, in CSS pixels of the window's content. */
export interface BrowserViewBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * Renderer -> main: show `tabId` over the placeholder at `bounds`, or hide every view
 * (`tabId: null`, or `visible: false` while a dialog/menu covers the placeholder).
 */
export interface BrowserViewPlacement {
  tabId: string | null;
  bounds?: BrowserViewBounds;
  visible: boolean;
}

/** One desktop browser tab as main reports it to the renderer. */
export interface DesktopBrowserTab {
  tabId: string;
  threadId?: string;
  url: string;
  title: string;
  loading: boolean;
  canGoBack?: boolean;
  canGoForward?: boolean;
  createdAt: string;
}

export type DesktopBrowserNavAction = "back" | "forward" | "reload" | "stop";

export interface DesktopBrowserHostStatus {
  /** Main's WebSocket to `<server>/ws/browser-host` is open. */
  connected: boolean;
  serverWsUrl: string;
  error?: string;
}

export interface Ton618DesktopAPI {
  runtimeConfig: DesktopRuntimeConfig;
  pickDirectory(defaultPath?: string): Promise<string | null>;
  /** Native dialog with multiSelections (TON-194): the picked folders in order, [] when cancelled. */
  pickDirectories(defaultPath?: string): Promise<string[]>;
  openExternal(url: string): Promise<void>;
  notify(payload: NotificationPayload): Promise<void>;
  reportChrome(payload: ChromeReportPayload): void;
  closeWindow(): void;
  onShortcut(listener: (action: DesktopShortcutAction) => void): () => void;
  daemon: {
    getStatus(): Promise<DaemonStatus>;
    start(serverWsUrl?: string): Promise<DaemonStatus>;
    stop(): Promise<DaemonStatus>;
    onStatus(listener: (status: DaemonStatus) => void): () => void;
  };
  server: {
    getStatus(): Promise<ServerStatus>;
    restart(): Promise<void>;
  };
  /** The built-in browser (tabs are WebContentsViews in main, driven by `ton browser`). */
  browser: {
    listTabs(): Promise<DesktopBrowserTab[]>;
    openTab(input: { threadId?: string; url?: string }): Promise<DesktopBrowserTab>;
    navigate(tabId: string, url: string): Promise<DesktopBrowserTab>;
    nav(tabId: string, action: DesktopBrowserNavAction): Promise<DesktopBrowserTab>;
    closeTab(tabId: string): Promise<void>;
    /** Position (or hide) the native view over the renderer's placeholder. */
    place(placement: BrowserViewPlacement): void;
    onTabs(listener: (tabs: DesktopBrowserTab[]) => void): () => void;
    getHostStatus(): Promise<DesktopBrowserHostStatus>;
  };
  updater: {
    getStatus(): Promise<DesktopUpdateStatus>;
    onStatus(listener: (status: DesktopUpdateStatus) => void): () => void;
    checkForUpdates(): Promise<ManualUpdateCheckResult>;
    downloadUpdate(): Promise<void>;
    installUpdate(): Promise<void>;
    getPreferences(): Promise<UpdaterPreferences>;
    setAutomaticUpdates(enabled: boolean): Promise<UpdaterPreferences>;
  };
  probeLocalAuth(): Promise<LocalAuthProbeResult>;
  scanLocalSkillsAndMCP(): Promise<LocalDiscoveryResult>;
  desktopAuth: {
    getConnection(): Promise<PlatformDesktopConnection>;
    setConnection(input: DesktopSetConnectionInput): Promise<void>;
    startBrowserSignIn(): Promise<void>;
    signOut(): Promise<DesktopSignOutResult>;
    enrollRelay(): Promise<DesktopEnrollRelayResult>;
    declineEnroll(): Promise<void>;
    beginInAppSignIn(): Promise<string>;
    completeInAppSignIn(callbackUrl: string): Promise<{ ok: boolean; error?: string }>;
    onAuthChanged(
      listener: (payload: DesktopAuthChangedPayload) => void,
    ): () => void;
  };
}

export const IPC_CHANNELS = {
  RUNTIME_CONFIG_GET: "ton618:runtime-config:get",
  PICK_DIRECTORY: "ton618:dialog:pick-directory",
  PICK_DIRECTORIES: "ton618:dialog:pick-directories",
  OPEN_EXTERNAL: "ton618:shell:open-external",
  NOTIFY: "ton618:notification:show",
  REPORT_CHROME: "ton618:window:report-chrome",
  WINDOW_CLOSE: "ton618:window:close",
  SHORTCUT: "ton618:shortcut",
  DAEMON_GET_STATUS: "ton618:daemon:get-status",
  DAEMON_START: "ton618:daemon:start",
  DAEMON_STOP: "ton618:daemon:stop",
  DAEMON_STATUS: "ton618:daemon:status",
  SERVER_GET_STATUS: "ton618:server:get-status",
  SERVER_RESTART: "ton618:server:restart",
  UPDATER_GET_STATUS: "ton618:updater:get-status",
  UPDATER_STATUS: "ton618:updater:status",
  UPDATER_CHECK: "ton618:updater:check",
  UPDATER_DOWNLOAD: "ton618:updater:download",
  UPDATER_INSTALL: "ton618:updater:install",
  UPDATER_GET_PREFERENCES: "ton618:updater:get-preferences",
  UPDATER_SET_AUTOMATIC_UPDATES: "ton618:updater:set-automatic-updates",
  BROWSER_LIST_TABS: "ton618:browser:list-tabs",
  BROWSER_OPEN_TAB: "ton618:browser:open-tab",
  BROWSER_NAVIGATE: "ton618:browser:navigate",
  BROWSER_NAV: "ton618:browser:nav",
  BROWSER_CLOSE_TAB: "ton618:browser:close-tab",
  BROWSER_PLACE: "ton618:browser:place",
  BROWSER_TABS: "ton618:browser:tabs",
  BROWSER_HOST_STATUS: "ton618:browser:host-status",
  LOCAL_PROBE_AUTH: "ton618:local:probe-auth",
  LOCAL_SCAN_SKILLS_MCP: "ton618:local:scan-skills-mcp",
  AUTH_GET_CONNECTION: "ton618:auth:get-connection",
  AUTH_SET_CONNECTION: "ton618:auth:set-connection",
  AUTH_START_BROWSER_SIGNIN: "ton618:auth:start-browser-signin",
  AUTH_SIGN_OUT: "ton618:auth:sign-out",
  AUTH_ENROLL_RELAY: "ton618:auth:enroll-relay",
  AUTH_DECLINE_ENROLL: "ton618:auth:decline-enroll",
  AUTH_BEGIN_INAPP_SIGNIN: "ton618:auth:begin-inapp-signin",
  AUTH_COMPLETE_INAPP_SIGNIN: "ton618:auth:complete-inapp-signin",
  AUTH_CHANGED: "ton618:auth-changed",
} as const;

export function normalizePlatformOS(platform: string): DesktopPlatformOS {
  switch (platform) {
    case "darwin":
      return "macos";
    case "win32":
      return "windows";
    case "linux":
      return "linux";
    default:
      return "unknown";
  }
}

export function isDesktopShortcutAction(
  value: unknown,
): value is DesktopShortcutAction {
  if (typeof value !== "string") return false;
  if (
    value === "new-tab" ||
    value === "close-tab" ||
    value === "new-thread" ||
    value === "settings" ||
    value === "command-palette"
  ) {
    return true;
  }
  return /^switch-tab:[1-9]$/.test(value);
}
