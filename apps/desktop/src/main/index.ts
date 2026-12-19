import {
  app,
  BrowserWindow,
  dialog,
  Menu,
  powerMonitor,
  nativeImage,
  nativeTheme,
  safeStorage,
  screen,
  session,
  type MenuItemConstructorOptions,
} from "electron";
import { electronApp, is, optimizer } from "@electron-toolkit/utils";
import fixPath from "fix-path";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import {
  IPC_CHANNELS,
  type DesktopShortcutAction,
} from "../shared/ipc-types";
import { AuthManager } from "./auth-manager";
import { BrowserHostBridge } from "./browser/host-bridge";
import { broadcastTabsToRenderers, registerBrowserIpc } from "./browser/ipc";
import { BrowserManager } from "./browser/manager";
import { DaemonManager } from "./daemon-manager";
import { openExternalSafely, registerIpcHandlers } from "./ipc-handlers";
import { isTrustedSender, registerAppWebContents, setAppRendererEntry } from "./ipc-guard";
import { applyLegacyEnv } from "./env-compat";
import { migrateLegacyUserData } from "./profile-migration";
import { buildAppCsp, deepLinkSchemesFor, findDeepLinkArg, parseGalaxiaDeepLink } from "./security";
import { DESKTOP_PROFILE } from "../shared/profile";
import { SERVICE_LABEL_DEFAULT } from "./daemon-service";
import { ServerManager } from "./server-manager";
import { setupAutoUpdater, type AutoUpdaterHandle } from "./updater";
import {
  loadWindowState,
  MIN_WINDOW_HEIGHT,
  MIN_WINDOW_WIDTH,
  resolveWindowOptions,
  saveWindowStateToFile,
  snapshotWindowState,
  windowStateFilePath,
} from "./window-state";

// TON-187: TON618_* env vars still work (copied to GALAXIA_* with one deprecation line).
// Must run before anything below reads the environment.
applyLegacyEnv();

function appendMissingPathDirs(
  currentPath: string,
  fallbackDirs: readonly string[],
  separator = ":",
): string {
  const existing = currentPath.split(separator).filter(Boolean);
  const seen = new Set(existing);
  const missing = fallbackDirs.filter((dir) => !seen.has(dir));
  return [...existing, ...missing].join(separator);
}

// Recover user login-shell PATH early on macOS/Linux GUI launches so spawned
// server/daemon/harness CLIs find claude, codex, opencode, ssh, docker, etc.
if (process.platform !== "win32") {
  try {
    const fixPathFn =
      typeof fixPath === "function"
        ? fixPath
        : (fixPath as unknown as { default?: () => void }).default;
    fixPathFn?.();
  } catch {
    // Non-fatal: append known standard bin paths below as fallback.
  }
  process.env.PATH = appendMissingPathDirs(process.env.PATH ?? "", [
    "/opt/homebrew/bin",
    "/usr/local/bin",
    join(homedir(), ".local/bin"),
    join(homedir(), ".bun/bin"),
  ]);
}

// TON-190: a build for another server (its own profile) runs its own background device service
// with its own pairing file, so it never takes over the public app's device on this computer.
if (DESKTOP_PROFILE.serviceLabel !== SERVICE_LABEL_DEFAULT && !process.env.GALAXIA_SERVICE_LABEL?.trim()) {
  process.env.GALAXIA_SERVICE_LABEL = DESKTOP_PROFILE.serviceLabel;
}
if (DESKTOP_PROFILE.daemonConfig && !process.env.GALAXIA_DAEMON_CONFIG?.trim()) {
  process.env.GALAXIA_DAEMON_CONFIG = DESKTOP_PROFILE.daemonConfig.replace(/^~(?=$|\/)/, homedir());
}

const BUNDLED_ICON_PATH = join(__dirname, "../../resources/icon.png").replace(
  "app.asar",
  "app.asar.unpacked",
);

let mainWindow: BrowserWindow | null = null;
let windowStateTimer: ReturnType<typeof setTimeout> | null = null;
let isQuitting = false;
let quitAnswered = false;
let takeOfflineOnQuit = false;
let cleanupIpc: (() => void) | null = null;
let updaterHandle: AutoUpdaterHandle | null = null;
let authManager: AuthManager | null = null;
let pendingDeepLinkUrl: string | null = null;

function extractDeepLinkFromArgv(argv: readonly string[]): string | null {
  return findDeepLinkArg(argv);
}

function handleIncomingDeepLink(rawUrl: string): void {
  // Only `galaxia://auth/callback?code=…&nonce=…` is accepted (see security.ts); anything else
  // from the OS is dropped before it reaches the auth manager.
  if (!parseGalaxiaDeepLink(rawUrl)) {
    console.warn("[galaxia:security] ignored malformed galaxia:// deep link");
    return;
  }
  if (!authManager) {
    pendingDeepLinkUrl = rawUrl;
    return;
  }
  void authManager.handleDeepLink(rawUrl).then((result) => {
    if (result.handled) {
      focusMainWindow();
      if (!result.ok && result.error) {
        console.warn(`[galaxia:auth] deep link failed: ${result.error}`);
      }
    }
  });
}

const serverManager = new ServerManager();

/**
 * The person turned "open at login" off in System Settings after the app turned it on once: a
 * marker in userData keeps the app from turning it back on at every launch.
 */
function readLoginItemOptOut(): boolean {
  const marker = join(app.getPath("userData"), "login-item-registered");
  if (existsSync(marker)) return true;
  try {
    writeFileSync(marker, `${new Date().toISOString()}\n`, { mode: 0o600 });
  } catch {
    // Not fatal: at worst the login item is offered again next launch.
  }
  return false;
}

/** The local owner secret galaxia-server writes on this computer (undefined when absent). */
function readLocalSecret(): string | undefined {
  const configured =
    process.env.GALAXIA_LOCAL_SECRET_FILE?.trim() || process.env.TON618_LOCAL_SECRET_FILE?.trim();
  const files = configured
    ? [configured.replace(/^~(?=$|\/)/, homedir())]
    : [join(homedir(), ".galaxia", "local-secret"), join(homedir(), ".ton618", "local-secret")];
  for (const file of files) {
    try {
      const secret = readFileSync(file, "utf8").trim();
      // Secrets minted before TON-187 start with ton_ls_: still accepted.
      if (secret.startsWith("galaxia_ls_") || secret.startsWith("ton_ls_")) return secret;
    } catch {
      // try the next location
    }
  }
  return undefined;
}

/** Whether url targets the API server this app talks to, on a loopback host. */
function isLocalServerRequest(url: string): boolean {
  try {
    const target = new URL(url);
    const api = new URL(serverManager.apiBaseUrl);
    const host = api.hostname.replace(/^\[|\]$/g, "").toLowerCase();
    const loopback = host === "localhost" || host === "::1" || /^127\.\d+\.\d+\.\d+$/.test(host);
    return loopback && target.hostname === api.hostname && target.port === api.port;
  } catch {
    return false;
  }
}
const daemonManager = new DaemonManager(serverManager.wsBaseUrl);

// Built-in browser: tabs live in main and are driven by `galaxia browser ...` through the server.
let browserHostBridge: BrowserHostBridge | null = null;
const browserManager = new BrowserManager({
  onTabsChanged: (tabs) => {
    browserHostBridge?.pushTabs(tabs);
    broadcastTabsToRenderers(tabs);
  },
});
browserHostBridge = new BrowserHostBridge({
  wsBaseUrl: serverManager.wsBaseUrl,
  executor: browserManager,
  appVersion: app.getVersion(),
  // TON-135: the server ties the browser to whoever the host socket authenticates as. In local
  // mode that is the local owner, by its secret (loopback servers only, like every other
  // request this app makes).
  authorization: () => {
    if (!isLocalServerRequest(serverManager.apiBaseUrl)) return undefined;
    const secret = readLocalSecret();
    return secret ? `Bearer ${secret}` : undefined;
  },
  log: (message) => console.log(`[galaxia:browser-host] ${message}`),
});
let cleanupBrowserIpc: (() => void) | null = null;

// The app renderer document: the bundled file in builds, the Vite server in `electron-vite dev`.
const RENDERER_ENTRY_FILE = join(__dirname, "../renderer/index.html");
const DEV_RENDERER_URL =
  is.dev && process.env["ELECTRON_RENDERER_URL"] ? process.env["ELECTRON_RENDERER_URL"] : undefined;
const RENDERER_URL = DEV_RENDERER_URL ?? pathToFileURL(RENDERER_ENTRY_FILE).toString();
setAppRendererEntry({ url: RENDERER_URL });

/** Content-Security-Policy for the app renderer (never applied to browser tabs). */
function currentAppCsp(): string {
  const apiBaseUrls = [serverManager.apiBaseUrl];
  if (authManager) {
    apiBaseUrls.push(authManager.activeApiBaseUrl(serverManager.apiBaseUrl));
  }
  return buildAppCsp({ apiBaseUrls, devServerUrl: DEV_RENDERER_URL });
}

/**
 * Lock down the app's default session (TON-115): CSP on the app document, no permission
 * prompts (the app needs none), and a refusal for anything that tries to attach a <webview>.
 * The built-in browser runs in its own `persist:ton618-browser` session (browser/manager.ts).
 */
function hardenDefaultSession(): void {
  const ses = session.defaultSession;
  ses.webRequest.onHeadersReceived((details, callback) => {
    // Only the app's own main-frame document gets the policy; the renderer cannot override it.
    if (details.resourceType === "mainFrame" && isAppDocumentUrl(details.url)) {
      const headers = { ...(details.responseHeaders ?? {}) };
      for (const key of Object.keys(headers)) {
        if (key.toLowerCase() === "content-security-policy") delete headers[key];
      }
      headers["Content-Security-Policy"] = [currentAppCsp()];
      callback({ responseHeaders: headers });
      return;
    }
    callback({});
  });
  ses.setPermissionRequestHandler((_wc, permission, callback) => {
    // Clipboard writes for the Copy buttons; nothing else (camera, mic, geolocation, ...).
    callback(permission === "clipboard-sanitized-write");
  });
  ses.setPermissionCheckHandler((_wc, permission) => permission === "clipboard-sanitized-write");
}

function isAppDocumentUrl(url: string): boolean {
  try {
    const target = new URL(url);
    const entry = new URL(RENDERER_URL);
    if (entry.protocol === "file:") {
      return target.protocol === "file:" && target.pathname === entry.pathname;
    }
    return target.origin === entry.origin;
  } catch {
    return false;
  }
}

function getWindowStatePath(): string {
  return windowStateFilePath(app.getPath("userData"));
}

function saveMainWindowState(): void {
  if (windowStateTimer) {
    clearTimeout(windowStateTimer);
    windowStateTimer = null;
  }
  if (!mainWindow || mainWindow.isDestroyed()) return;
  const snapshot = snapshotWindowState(mainWindow);
  if (snapshot) {
    saveWindowStateToFile(getWindowStatePath(), snapshot);
  }
}

function scheduleWindowStateSave(): void {
  if (windowStateTimer) clearTimeout(windowStateTimer);
  windowStateTimer = setTimeout(saveMainWindowState, 400);
}

function focusMainWindow(): void {
  if (!mainWindow || mainWindow.isDestroyed()) {
    createMainWindow();
    return;
  }
  if (mainWindow.isMinimized()) {
    mainWindow.restore();
  }
  mainWindow.show();
  mainWindow.focus();
}

function sendShortcut(action: DesktopShortcutAction): void {
  const target = BrowserWindow.getFocusedWindow() ?? mainWindow;
  if (!target || target.isDestroyed()) {
    if (action === "settings" || action === "new-tab" || action === "new-thread") {
      const created = createMainWindow();
      created.webContents.once("did-finish-load", () => {
        if (!created.isDestroyed()) {
          created.webContents.send(IPC_CHANNELS.SHORTCUT, action);
        }
      });
    }
    return;
  }
  target.webContents.send(IPC_CHANNELS.SHORTCUT, action);
}

function installApplicationMenu(): void {
  const isMac = process.platform === "darwin";

  const tabSwitchItems: MenuItemConstructorOptions[] = Array.from(
    { length: 9 },
    (_, idx) => {
      const n = idx + 1;
      return {
        label: n === 9 ? "Select Last Tab" : `Select Tab ${n}`,
        accelerator: `CmdOrCtrl+${n}`,
        click: () => sendShortcut(`switch-tab:${n}`),
      };
    },
  );

  const template: MenuItemConstructorOptions[] = [
    ...(isMac
      ? [
          {
            label: app.name,
            submenu: [
              { role: "about" as const },
              {
                label: "Check for Updates...",
                click: () => {
                  focusMainWindow();
                  void updaterHandle?.checkForUpdatesFromMenu();
                },
              },
              { type: "separator" as const },
              {
                label: "Settings...",
                accelerator: "CmdOrCtrl+,",
                click: () => sendShortcut("settings"),
              },
              { type: "separator" as const },
              { role: "services" as const },
              { type: "separator" as const },
              { role: "hide" as const },
              { role: "hideOthers" as const },
              { role: "unhide" as const },
              { type: "separator" as const },
              { role: "quit" as const },
            ],
          },
        ]
      : []),
    {
      label: "File",
      submenu: [
        {
          label: "New Thread",
          accelerator: "CmdOrCtrl+N",
          click: () => sendShortcut("new-thread"),
        },
        {
          label: "New Tab",
          accelerator: "CmdOrCtrl+T",
          click: () => sendShortcut("new-tab"),
        },
        {
          label: "Close Tab",
          accelerator: "CmdOrCtrl+W",
          click: () => sendShortcut("close-tab"),
        },
        ...(!isMac
          ? [
              { type: "separator" as const },
              {
                label: "Check for Updates...",
                click: () => {
                  focusMainWindow();
                  void updaterHandle?.checkForUpdatesFromMenu();
                },
              },
              {
                label: "Settings...",
                accelerator: "CmdOrCtrl+,",
                click: () => sendShortcut("settings"),
              },
            ]
          : []),
        { type: "separator" as const },
        isMac
          ? {
              label: "Close Window",
              accelerator: "Shift+CmdOrCtrl+W",
              role: "close" as const,
            }
          : { role: "quit" as const },
      ],
    },
    {
      label: "Edit",
      submenu: [
        { role: "undo" },
        { role: "redo" },
        { type: "separator" },
        { role: "cut" },
        { role: "copy" },
        { role: "paste" },
        ...(isMac
          ? [
              { role: "pasteAndMatchStyle" as const },
              { role: "delete" as const },
              { role: "selectAll" as const },
            ]
          : [
              { role: "delete" as const },
              { type: "separator" as const },
              { role: "selectAll" as const },
            ]),
      ],
    },
    {
      label: "View",
      submenu: [
        {
          label: "Command Palette",
          accelerator: "CmdOrCtrl+K",
          click: () => sendShortcut("command-palette"),
        },
        { type: "separator" },
        ...(is.dev
          ? [
              { role: "reload" as const },
              { role: "forceReload" as const },
              { role: "toggleDevTools" as const },
              { type: "separator" as const },
            ]
          : [
              {
                label: "Toggle Developer Tools",
                accelerator: isMac ? "Alt+Command+I" : "Ctrl+Shift+I",
                click: () => {
                  BrowserWindow.getFocusedWindow()?.webContents.toggleDevTools();
                },
              },
              { type: "separator" as const },
            ]),
        { role: "resetZoom" },
        { role: "zoomIn" },
        { role: "zoomOut" },
        { type: "separator" },
        { role: "togglefullscreen" },
      ],
    },
    {
      label: "Window",
      submenu: [
        { role: "minimize" },
        { role: "zoom" },
        { type: "separator" },
        ...tabSwitchItems,
        ...(isMac
          ? [{ type: "separator" as const }, { role: "front" as const }]
          : [{ role: "close" as const }]),
      ],
    },
  ];

  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

function createMainWindow(): BrowserWindow {
  const saved = loadWindowState(getWindowStatePath());
  const windowOpts = resolveWindowOptions(
    saved,
    screen.getAllDisplays().map((d) => d.workArea),
    screen.getPrimaryDisplay().workArea,
  );

  const isDark = nativeTheme.shouldUseDarkColors;
  const initialBg = isDark ? "#121214" : "#f4f4f6";
  const isMac = process.platform === "darwin";

  const win = new BrowserWindow({
    width: windowOpts.width,
    height: windowOpts.height,
    ...(windowOpts.x != null && windowOpts.y != null
      ? { x: windowOpts.x, y: windowOpts.y }
      : {}),
    minWidth: MIN_WINDOW_WIDTH,
    minHeight: MIN_WINDOW_HEIGHT,
    show: false,
    backgroundColor: initialBg,
    autoHideMenuBar: !isMac,
    titleBarStyle: isMac ? "hiddenInset" : "hidden",
    ...(isMac
      ? { trafficLightPosition: { x: 16, y: 12 } }
      : {
          titleBarOverlay: {
            color: initialBg,
            symbolColor: isDark ? "#f4f4f5" : "#18181b",
            height: 40,
          },
        }),
    ...((is.dev || process.platform === "linux") && existsSync(BUNDLED_ICON_PATH)
      ? { icon: BUNDLED_ICON_PATH }
      : {}),
    webPreferences: {
      preload: join(__dirname, "../preload/index.js"),
      sandbox: true,
      contextIsolation: true,
      nodeIntegration: false,
      nodeIntegrationInSubFrames: false,
      nodeIntegrationInWorker: false,
      webSecurity: true,
      allowRunningInsecureContent: false,
      webviewTag: false,
      navigateOnDragDrop: false,
    },
  });

  mainWindow = win;
  registerAppWebContents(win.webContents);

  win.on("resize", scheduleWindowStateSave);
  win.on("move", scheduleWindowStateSave);
  win.on("close", saveMainWindowState);
  win.on("closed", () => {
    if (mainWindow === win) {
      mainWindow = null;
    }
    // The hidden browser host window does not count: quit once the last app window closes.
    if (process.platform !== "darwin" && BrowserWindow.getAllWindows().length === 0) {
      app.quit();
    }
  });

  win.on("ready-to-show", () => {
    if (windowOpts.isFullScreen) {
      win.setFullScreen(true);
    } else if (windowOpts.isMaximized) {
      win.maximize();
    }
    win.show();
  });

  // Open external http/https links in the system browser and deny popups.
  win.webContents.setWindowOpenHandler((details) => {
    void openExternalSafely(details.url);
    return { action: "deny" };
  });

  const parsedRendererUrl = new URL(RENDERER_URL);

  win.webContents.on("will-navigate", (event, targetUrl) => {
    try {
      const parsed = new URL(targetUrl);
      if (parsedRendererUrl.protocol === "file:") {
        if (
          parsed.protocol === "file:" &&
          parsed.pathname === parsedRendererUrl.pathname
        ) {
          return;
        }
      } else if (parsed.origin === parsedRendererUrl.origin) {
        return;
      }
    } catch {
      // Block malformed navigation targets
    }
    event.preventDefault();
    void openExternalSafely(targetUrl);
  });

  // A redirect is a navigation the renderer did not choose: keep the window on the app.
  win.webContents.on("will-redirect", (event, targetUrl) => {
    if (!isAppDocumentUrl(targetUrl)) event.preventDefault();
  });

  if (DEV_RENDERER_URL) {
    void win.loadURL(DEV_RENDERER_URL);
  } else {
    void win.loadFile(RENDERER_ENTRY_FILE);
  }

  return win;
}

// Dev/test only: a separate profile so a second instance does not collide with the user's
// running app (single-instance lock, window state, browser cookies).
const userDataOverride = process.env.GALAXIA_DESKTOP_USER_DATA?.trim();
if (userDataOverride) {
  app.setPath("userData", userDataOverride);
} else {
  // TON-187: first launch of Galaxia moves the old "TON 618" profile (login, window state,
  // updater preferences) to the new userData directory.
  try {
    migrateLegacyUserData(app.getPath("appData"), join);
  } catch (err) {
    console.warn("[galaxia:desktop] could not migrate the old profile:", err);
  }
}

const gotSingleInstanceLock = app.requestSingleInstanceLock();
if (!gotSingleInstanceLock) {
  app.quit();
} else {
  // Register galaxia:// protocol handler for browser-based desktop sign-in callbacks. A scratch
  // profile (GALAXIA_DESKTOP_USER_DATA, dev/test runs) never takes the handler from the
  // installed app.
  // A build whose profile has no scheme (TON-190) signs in inside the app only.
  // The public build (scheme "galaxia") also keeps the pre-rename ton618:// scheme for this
  // release (TON-187), so links from an older server or bookmark still open the app.
  const schemes = deepLinkSchemesFor(DESKTOP_PROFILE.protocol);
  if (userDataOverride || schemes.length === 0) {
    // Leave the OS registration alone.
  } else if (process.defaultApp) {
    if (process.argv.length >= 2) {
      for (const scheme of schemes) {
        app.setAsDefaultProtocolClient(scheme, process.execPath, [resolve(process.argv[1]!)]);
      }
    }
  } else {
    for (const scheme of schemes) {
      app.setAsDefaultProtocolClient(scheme);
    }
  }

  // macOS deep links arrive via open-url (potentially before whenReady completes).
  app.on("open-url", (event, url) => {
    event.preventDefault();
    handleIncomingDeepLink(url);
  });

  // Windows/Linux deep links pass the URL in argv to a second instance.
  app.on("second-instance", (_event, argv) => {
    const deepLink = extractDeepLinkFromArgv(argv);
    if (deepLink) {
      handleIncomingDeepLink(deepLink);
    }
    focusMainWindow();
  });

  app.setName(DESKTOP_PROFILE.productName);
  // The macOS "About <product>" panel (app menu role "about") shows the build profile's
  // product name, the version, the icon and the server it belongs to.
  app.setAboutPanelOptions({
    applicationName: DESKTOP_PROFILE.productName,
    applicationVersion: app.getVersion(),
    version: app.getVersion(),
    copyright: `© ${new Date().getFullYear()} ${DESKTOP_PROFILE.productName}`,
    website: DESKTOP_PROFILE.serverUrl,
    ...(existsSync(BUNDLED_ICON_PATH) ? { iconPath: BUNDLED_ICON_PATH } : {}),
  });

  // Every webContents the app creates (app window, browser tabs): no <webview> tags, and no
  // window.open() that is not handled by a more specific handler (they set their own).
  app.on("web-contents-created", (_event, contents) => {
    contents.on("will-attach-webview", (event) => {
      event.preventDefault();
    });
    contents.setWindowOpenHandler(() => ({ action: "deny" }));
  });

  app.whenReady().then(async () => {
    electronApp.setAppUserModelId(DESKTOP_PROFILE.appId);

    // Logout, restart and shutdown quit the app without the "Keep online?" prompt (it would
    // block them); the device stays online (TON-143).
    powerMonitor.on("shutdown", () => {
      quitAnswered = true;
    });

    // TON-143: the app opens at login so its local server and daemon come back after a
    // restart. A device added in remote mode does not need this: it runs as a background
    // service on its own.
    if (app.isPackaged && !userDataOverride && process.platform === "darwin") {
      try {
        const login = app.getLoginItemSettings();
        if (!login.openAtLogin && !readLoginItemOptOut()) {
          app.setLoginItemSettings({ openAtLogin: true });
        }
      } catch (err) {
        console.warn("[galaxia:desktop] could not register the login item:", err);
      }
    }

    if (process.platform === "darwin" && is.dev && existsSync(BUNDLED_ICON_PATH)) {
      const dockIcon = nativeImage.createFromPath(BUNDLED_ICON_PATH);
      if (!dockIcon.isEmpty()) {
        app.dock?.setIcon(dockIcon);
      }
    }

    app.on("browser-window-created", (_event, window) => {
      optimizer.watchWindowShortcuts(window);
    });

    authManager = new AuthManager({
      userDataDir: app.getPath("userData"),
      daemonManager,
      safeStorage,
      openExternal: openExternalSafely,
      onModeTransition: async (mode) => {
        if (mode === "local") {
          await serverManager.ensureStarted();
          browserHostBridge?.start();
        } else {
          browserHostBridge?.stop();
        }
      },
    });

    hardenDefaultSession();

    // Strip Origin header on WebSocket upgrades so localhost / file:// renderer
    // origins connect cleanly to galaxia-server. Inject the appropriate auth token:
    // - Remote mode: Bearer <sessionToken> ONLY to the configured remote server
    //   (never inject local galaxia_ls_ secret in remote mode or to remote URLs).
    // - Local mode: local owner secret (~/.galaxia/local-secret) ONLY to loopback.
    session.defaultSession.webRequest.onBeforeSendHeaders(
      { urls: ["ws://*/*", "wss://*/*", "http://*/*", "https://*/*"] },
      (details, callback) => {
        const headers = details.requestHeaders;
        if (/^wss?:/i.test(details.url)) {
          delete headers["Origin"];
        }
        const hasAuthHeader = Object.keys(headers).some(
          (key) => key.toLowerCase() === "authorization",
        );
        // The app document is file://, so Chromium marks its calls to the remote server
        // "Sec-Fetch-Site: cross-site", and the server's login-CSRF check refuses the public
        // sign-in posts (password, email code). These are the app's own calls to the server it
        // is configured for (browser tabs use another session): drop that one header (TON-190).
        if (authManager?.isRemoteServerRequest(details.url)) {
          for (const key of Object.keys(headers)) {
            if (key.toLowerCase() === "sec-fetch-site" && headers[key] === "cross-site") delete headers[key];
          }
        }
        if (!hasAuthHeader && authManager) {
          if (authManager.getMode() === "remote") {
            if (authManager.isRemoteServerRequest(details.url)) {
              const sessionToken = authManager.getSessionToken();
              if (sessionToken) {
                headers["Authorization"] = `Bearer ${sessionToken}`;
              }
            }
          } else if (isLocalServerRequest(details.url)) {
            const secret = readLocalSecret();
            if (secret) {
              headers["Authorization"] = `Bearer ${secret}`;
            }
          }
        }
        callback({ requestHeaders: headers });
      },
    );

    cleanupIpc = registerIpcHandlers({
      serverManager,
      daemonManager,
      authManager,
      getMainWindow: () => mainWindow,
    });
    cleanupBrowserIpc = registerBrowserIpc(browserManager, browserHostBridge!);

    let serverWasManagedBeforeInstall = false;
    updaterHandle = setupAutoUpdater({
      getWindows: () => BrowserWindow.getAllWindows(),
      isTrustedSender: (event) => isTrustedSender(event as Electron.IpcMainInvokeEvent),
      onBeforeInstall: async () => {
        saveMainWindowState();
        serverWasManagedBeforeInstall = serverManager.isManaged();
        await Promise.allSettled([daemonManager.stop(), serverManager.stop()]);
      },
      onInstallAborted: async () => {
        if (serverWasManagedBeforeInstall) {
          serverWasManagedBeforeInstall = false;
          await serverManager.ensureStarted();
        }
      },
      onBeforeQuitForUpdate: () => {
        saveMainWindowState();
      },
    });

    installApplicationMenu();

    if (authManager.getMode() === "local") {
      // Ensure local server is healthy (or attach to existing one) before opening window.
      await serverManager.ensureStarted();
      // Register as the server's browser host (reconnects with backoff until the app quits).
      browserHostBridge?.start();
    } else if (authManager.isSignedIn()) {
      void authManager.startSavedRelayOrEnroll();
    }

    createMainWindow();

    // Handle any galaxia:// deep link that arrived before app initialization completed.
    const initialDeepLink =
      pendingDeepLinkUrl ?? extractDeepLinkFromArgv(process.argv);
    pendingDeepLinkUrl = null;
    if (initialDeepLink) {
      handleIncomingDeepLink(initialDeepLink);
    }

    app.on("activate", () => {
      // Do not reopen the old bundle while Squirrel/ShipIt replaces it.
      if (updaterHandle?.isQuittingForUpdate()) return;
      if (BrowserWindow.getAllWindows().length === 0) {
        createMainWindow();
      } else {
        focusMainWindow();
      }
    });
  });

  app.on("window-all-closed", () => {
    if (process.platform !== "darwin") {
      // Closing the window is not "quit from the menu": the device stays online (TON-143).
      quitAnswered = true;
      app.quit();
    }
  });

  app.on("will-quit", () => {
    updaterHandle?.dispose();
    updaterHandle = null;
  });

  app.on("before-quit", (event) => {
    if (isQuitting) return;
    // TON-143: quitting from the menu while this computer is a device asks whether to keep it
    // online (the background service keeps running) or take it offline.
    if (
      !quitAnswered &&
      !updaterHandle?.isQuittingForUpdate() &&
      daemonManager.isServiceMode()
    ) {
      event.preventDefault();
      const choice = dialog.showMessageBoxSync({
        type: "question",
        buttons: ["Keep online", "Take offline", "Cancel"],
        defaultId: 0,
        cancelId: 2,
        message: "Keep this computer online?",
        detail:
          "Agents can keep running here after you quit. Take it offline to stop them until you open Galaxia again.",
      });
      if (choice === 2) return;
      quitAnswered = true;
      takeOfflineOnQuit = choice === 1;
      app.quit();
      return;
    }
    isQuitting = true;
    saveMainWindowState();
    event.preventDefault();
    cleanupIpc?.();
    cleanupIpc = null;
    cleanupBrowserIpc?.();
    cleanupBrowserIpc = null;
    browserHostBridge?.stop();
    browserManager.dispose();
    const daemonDone = takeOfflineOnQuit
      ? daemonManager.stopService().then(() => daemonManager.stop())
      : daemonManager.stop();
    void Promise.allSettled([daemonDone, serverManager.stop()]).finally(
      () => {
        app.quit();
      },
    );
  });
}
