import type {
  LocalAuthProbeResult,
  LocalDiscoveryResult,
  PlatformDesktopConnection,
} from "@galaxia/core";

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

export interface GalaxiaDesktopAPI {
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
  /** The built-in browser (tabs are WebContentsViews in main, driven by `galaxia browser`). */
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
  RUNTIME_CONFIG_GET: "galaxia:runtime-config:get",
  PICK_DIRECTORY: "galaxia:dialog:pick-directory",
  PICK_DIRECTORIES: "galaxia:dialog:pick-directories",
  OPEN_EXTERNAL: "galaxia:shell:open-external",
  NOTIFY: "galaxia:notification:show",
  REPORT_CHROME: "galaxia:window:report-chrome",
  WINDOW_CLOSE: "galaxia:window:close",
  SHORTCUT: "galaxia:shortcut",
  DAEMON_GET_STATUS: "galaxia:daemon:get-status",
  DAEMON_START: "galaxia:daemon:start",
  DAEMON_STOP: "galaxia:daemon:stop",
  DAEMON_STATUS: "galaxia:daemon:status",
  SERVER_GET_STATUS: "galaxia:server:get-status",
  SERVER_RESTART: "galaxia:server:restart",
  UPDATER_GET_STATUS: "galaxia:updater:get-status",
  UPDATER_STATUS: "galaxia:updater:status",
  UPDATER_CHECK: "galaxia:updater:check",
  UPDATER_DOWNLOAD: "galaxia:updater:download",
  UPDATER_INSTALL: "galaxia:updater:install",
  UPDATER_GET_PREFERENCES: "galaxia:updater:get-preferences",
  UPDATER_SET_AUTOMATIC_UPDATES: "galaxia:updater:set-automatic-updates",
  BROWSER_LIST_TABS: "galaxia:browser:list-tabs",
  BROWSER_OPEN_TAB: "galaxia:browser:open-tab",
  BROWSER_NAVIGATE: "galaxia:browser:navigate",
  BROWSER_NAV: "galaxia:browser:nav",
  BROWSER_CLOSE_TAB: "galaxia:browser:close-tab",
  BROWSER_PLACE: "galaxia:browser:place",
  BROWSER_TABS: "galaxia:browser:tabs",
  BROWSER_HOST_STATUS: "galaxia:browser:host-status",
  LOCAL_PROBE_AUTH: "galaxia:local:probe-auth",
  LOCAL_SCAN_SKILLS_MCP: "galaxia:local:scan-skills-mcp",
  AUTH_GET_CONNECTION: "galaxia:auth:get-connection",
  AUTH_SET_CONNECTION: "galaxia:auth:set-connection",
  AUTH_START_BROWSER_SIGNIN: "galaxia:auth:start-browser-signin",
  AUTH_SIGN_OUT: "galaxia:auth:sign-out",
  AUTH_ENROLL_RELAY: "galaxia:auth:enroll-relay",
  AUTH_DECLINE_ENROLL: "galaxia:auth:decline-enroll",
  AUTH_BEGIN_INAPP_SIGNIN: "galaxia:auth:begin-inapp-signin",
  AUTH_COMPLETE_INAPP_SIGNIN: "galaxia:auth:complete-inapp-signin",
  AUTH_CHANGED: "galaxia:auth-changed",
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
