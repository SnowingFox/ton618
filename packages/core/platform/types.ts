import type {
  LocalAuthProbeResult,
  LocalDiscoveryResult,
} from "../protocol/auth";
import type { ThreadDetail } from "../protocol/targets";

export interface StorageAdapter {
  getItem(key: string): string | null;
  /** False: the browser did not save it (its storage is full, blocked or switched off). */
  setItem(key: string, value: string): boolean;
  removeItem(key: string): void;
  keys(): string[];
}

/** A persisted thread detail window (see `PlatformSnapshotCache`). */
export interface ThreadSnapshotRecord {
  scope: string;
  threadId: string;
  latestSeq: number;
  /** Epoch ms when the snapshot was written. */
  savedAt: number;
  detail: ThreadDetail;
}

/**
 * Async, persistent cache of recent thread detail windows, keyed by a scope (server
 * origin + signed-in user + workspace) and thread id. Bounded (LRU); every method
 * resolves even when storage fails, so callers treat a miss and an error the same.
 */
export interface PlatformSnapshotCache {
  get(scope: string, threadId: string): Promise<ThreadSnapshotRecord | null>;
  put(scope: string, threadId: string, detail: ThreadDetail, latestSeq: number): Promise<void>;
  /** Drop the thread's snapshot in every scope (rewind, edit, delete, archive). */
  delete(threadId: string): Promise<void>;
  /** Drop everything (sign-out). */
  clear(): Promise<void>;
}

export type PlatformOS = "macos" | "windows" | "linux" | "web" | "unknown";

export interface PlatformDirectoryPickerOptions {
  defaultPath?: string;
  title?: string;
}

export interface PlatformNotificationOptions {
  title: string;
  body?: string;
  threadId?: string;
  silent?: boolean;
}

export interface PlatformChromeState {
  title?: string;
  themeMode?: "light" | "dark";
  backgroundColor?: string;
  unreadCount?: number;
}

export interface PlatformDaemonStatus {
  running: boolean;
  connected: boolean;
  nodeId?: string;
  version?: string;
  pid?: number;
  error?: string;
}

export interface PlatformDaemonBridge {
  getStatus(): Promise<PlatformDaemonStatus>;
  start?(): Promise<void>;
  stop?(): Promise<void>;
  restart?(): Promise<void>;
  onStatusChange?(listener: (status: PlatformDaemonStatus) => void): () => void;
}

export interface UpdaterPreferences {
  automaticUpdates: boolean;
}

export type UpdateStatus =
  | { state: "idle" }
  | { state: "checking"; userInitiated?: boolean }
  | {
      state: "available";
      version: string;
      releaseUrl?: string;
      releaseNotes?: string;
      publishedAt?: string;
      /** True when this host can detect updates but cannot self-install (Web or unpackaged dev). */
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

export interface PlatformUpdaterBridge {
  /** Current running app version (Desktop bundle version or Web/Server version). */
  currentVersion: string;
  /** True when the host supports downloading and restarting to apply an update. */
  canInstall: boolean;
  /** Read the latest known updater status. */
  getStatus(): Promise<UpdateStatus>;
  /** Subscribe to live updater status transitions. */
  onStatusChange(listener: (status: UpdateStatus) => void): () => void;
  /** Trigger an explicit user-initiated check for updates. */
  checkForUpdates(): Promise<ManualUpdateCheckResult>;
  /** Download an available update (Desktop; no-op when autoDownload already started). */
  downloadUpdate?(): Promise<void>;
  /** Quit and apply a downloaded update (Desktop). */
  installUpdate?(): Promise<void>;
  /** Read persisted automatic-update preference. */
  getPreferences?(): Promise<UpdaterPreferences>;
  /** Persist automatic-update preference and re-arm or tear down background timers. */
  setAutomaticUpdates?(enabled: boolean): Promise<UpdaterPreferences>;
}

/** A tab of the desktop app's built-in browser (same shape as protocol BrowserTab). */
export interface PlatformBrowserTab {
  tabId: string;
  threadId?: string;
  url: string;
  title: string;
  loading: boolean;
  canGoBack?: boolean;
  canGoForward?: boolean;
  createdAt: string;
}

/** CSS-pixel rectangle of the browser placeholder, relative to the window's viewport. */
export interface PlatformBrowserBounds {
  x: number;
  y: number;
  width: number;
  height: number;
}

/**
 * The desktop app's built-in browser. Tabs live in the main process (so agents can drive
 * them with `ton browser ...` while no one looks); the renderer positions the live view
 * over a placeholder element by reporting its bounds.
 */
export interface PlatformBrowserBridge {
  listTabs(): Promise<PlatformBrowserTab[]>;
  openTab(input: { threadId?: string; url?: string }): Promise<PlatformBrowserTab>;
  navigate(tabId: string, url: string): Promise<PlatformBrowserTab>;
  nav(tabId: string, action: "back" | "forward" | "reload" | "stop"): Promise<PlatformBrowserTab>;
  closeTab(tabId: string): Promise<void>;
  /** Show `tabId` at `bounds`, or hide (tabId null / visible false). */
  place(placement: {
    tabId: string | null;
    bounds?: PlatformBrowserBounds;
    visible: boolean;
  }): void;
  onTabs(listener: (tabs: PlatformBrowserTab[]) => void): () => void;
}

export interface PlatformDesktopConnection {
  mode: "local" | "remote";
  remoteUrl: string;
  signedIn: boolean;
  userId?: string;
  nodeId?: string;
  relayOnline?: boolean;
  /**
   * TON-143 / audit R3: signed in, but not yet asked whether this computer should be added as a
   * device. Sign-in never adds it by itself; show "Add this Mac" once (enrollRelay adds it,
   * declineEnroll stops asking).
   */
  enrollPending?: boolean;
}

export interface PlatformDesktopAuthBridge {
  getConnection: () => Promise<PlatformDesktopConnection>;
  setConnection: (input: {
    mode: "local" | "remote";
    remoteUrl?: string;
  }) => Promise<void>;
  startBrowserSignIn: () => Promise<void>;
  /** revoked: the server confirmed it ended the session (local credentials are cleared anyway). */
  signOut: () => Promise<{ revoked: boolean; error?: string } | void>;
  enrollRelay: () => Promise<{ ok: boolean; nodeId?: string; error?: string }>;
  /** "Not now" on the one-time "Add this Mac" prompt (desktop builds with TON-143). */
  declineEnroll?: () => Promise<void>;
  /**
   * In-app sign-in (TON-190): a one-time nonce to send with the credentials, then the
   * `…://auth/callback` URL the server answers, exchanged for this app's session. Lets the
   * desktop sign in with a password or email code without a browser round trip.
   */
  beginInAppSignIn?: () => Promise<string>;
  completeInAppSignIn?: (callbackUrl: string) => Promise<{ ok: boolean; error?: string }>;
}

export interface PlatformAdapter {
  isDesktop: boolean;
  os: PlatformOS;
  appVersion?: string;
  apiBaseUrl: string;
  wsBaseUrl: string;
  /**
   * Bearer token for the API and WebSockets (an API key for a remote server). Undefined for
   * the local owner: the browser holds the local-owner cookie, and the desktop main process
   * and the Vite dev proxy add the local secret themselves.
   */
  getAuthToken?(): string | null | undefined;
  pickDirectory?(
    options?: PlatformDirectoryPickerOptions,
  ): Promise<string | null>;
  /**
   * Desktop only (TON-194): the native folder dialog with multi-select. Resolves to the picked
   * absolute paths in order, [] when cancelled. Folders on this computer only.
   */
  pickDirectories?(
    options?: PlatformDirectoryPickerOptions,
  ): Promise<string[]>;
  openExternal(url: string): Promise<void> | void;
  /** Ads under answers, each off unless the host switched it on: real ones, and the built-in sample. */
  answerAds?: { live: boolean; sample: boolean };
  notify?(options: PlatformNotificationOptions): Promise<void> | void;
  reportChrome?(state: PlatformChromeState): void;
  daemon?: PlatformDaemonBridge;
  updater?: PlatformUpdaterBridge;
  /** Desktop only: the built-in browser. Absent on the web build. */
  browser?: PlatformBrowserBridge;
  /** Desktop only: probe local Magpie, Claude Code & Codex logins over IPC. */
  probeLocalAuth?: () => Promise<LocalAuthProbeResult | null>;
  /** Desktop only: scan ~/.claude, ~/.codex, ~/.agents skills & MCP servers over IPC. */
  scanLocalSkillsAndMCP?: () => Promise<LocalDiscoveryResult | null>;
  /** Desktop only: manage local/remote server connection, browser sign-in & relay enrollment. */
  desktopAuth?: PlatformDesktopAuthBridge;
  /** Persistent thread snapshots so reopened threads paint before the network answers. */
  snapshotCache?: PlatformSnapshotCache;
}
