export interface StorageAdapter {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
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
  openExternal(url: string): Promise<void> | void;
  notify?(options: PlatformNotificationOptions): Promise<void> | void;
  reportChrome?(state: PlatformChromeState): void;
  daemon?: PlatformDaemonBridge;
  updater?: PlatformUpdaterBridge;
}
