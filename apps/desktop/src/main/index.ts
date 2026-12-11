import {
  app,
  BrowserWindow,
  Menu,
  nativeImage,
  nativeTheme,
  screen,
  type MenuItemConstructorOptions,
} from "electron";
import { electronApp, is, optimizer } from "@electron-toolkit/utils";
import fixPath from "fix-path";
import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import {
  IPC_CHANNELS,
  type DesktopShortcutAction,
} from "../shared/ipc-types";
import { BrowserHostBridge } from "./browser/host-bridge";
import { broadcastTabsToRenderers, registerBrowserIpc } from "./browser/ipc";
import { BrowserManager } from "./browser/manager";
import { DaemonManager } from "./daemon-manager";
import { openExternalSafely, registerIpcHandlers } from "./ipc-handlers";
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

const BUNDLED_ICON_PATH = join(__dirname, "../../resources/icon.png").replace(
  "app.asar",
  "app.asar.unpacked",
);

let mainWindow: BrowserWindow | null = null;
let windowStateTimer: ReturnType<typeof setTimeout> | null = null;
let isQuitting = false;
let cleanupIpc: (() => void) | null = null;
let updaterHandle: AutoUpdaterHandle | null = null;

const serverManager = new ServerManager();

/** The local owner secret ton618-server writes on this computer (undefined when absent). */
function readLocalSecret(): string | undefined {
  const configured = process.env.TON618_LOCAL_SECRET_FILE?.trim();
  const file = configured
    ? configured.replace(/^~(?=$|\/)/, homedir())
    : join(homedir(), ".ton618", "local-secret");
  try {
    const secret = readFileSync(file, "utf8").trim();
    return secret.startsWith("ton_ls_") ? secret : undefined;
  } catch {
    return undefined;
  }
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

// Built-in browser: tabs live in main and are driven by `ton browser ...` through the server.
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
  log: (message) => console.log(`[ton618:browser-host] ${message}`),
});
let cleanupBrowserIpc: (() => void) | null = null;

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
    },
  });

  mainWindow = win;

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

  // Strip Origin header on WebSocket upgrades so localhost / file:// renderer
  // origins connect cleanly to ton618-server. Requests to the local server also
  // carry the local owner secret (~/.ton618/local-secret): with machines enabled
  // the server only trusts loopback callers that present it, and the renderer
  // (sandboxed, file://) cannot read it. Remote servers never get it.
  win.webContents.session.webRequest.onBeforeSendHeaders(
    { urls: ["ws://*/*", "wss://*/*", "http://*/*", "https://*/*"] },
    (details, callback) => {
      const headers = details.requestHeaders;
      if (/^wss?:/i.test(details.url)) {
        delete headers["Origin"];
      }
      if (isLocalServerRequest(details.url) && !headers["Authorization"]) {
        const secret = readLocalSecret();
        if (secret) headers["Authorization"] = `Bearer ${secret}`;
      }
      callback({ requestHeaders: headers });
    },
  );

  // Open external http/https links in the system browser and deny popups.
  win.webContents.setWindowOpenHandler((details) => {
    void openExternalSafely(details.url);
    return { action: "deny" };
  });

  const rendererEntry = join(__dirname, "../renderer/index.html");
  const rendererUrl =
    is.dev && process.env["ELECTRON_RENDERER_URL"]
      ? process.env["ELECTRON_RENDERER_URL"]
      : pathToFileURL(rendererEntry).toString();
  const parsedRendererUrl = new URL(rendererUrl);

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

  if (is.dev && process.env["ELECTRON_RENDERER_URL"]) {
    void win.loadURL(process.env["ELECTRON_RENDERER_URL"]);
  } else {
    void win.loadFile(rendererEntry);
  }

  return win;
}

// Dev/test only: a separate profile so a second instance does not collide with the user's
// running app (single-instance lock, window state, browser cookies).
const userDataOverride = process.env.TON618_DESKTOP_USER_DATA?.trim();
if (userDataOverride) {
  app.setPath("userData", userDataOverride);
}

const gotSingleInstanceLock = app.requestSingleInstanceLock();
if (!gotSingleInstanceLock) {
  app.quit();
} else {
  app.on("second-instance", () => {
    focusMainWindow();
  });

  app.setName("TON 618");

  app.whenReady().then(async () => {
    electronApp.setAppUserModelId("dev.ton618.desktop");

    if (process.platform === "darwin" && is.dev && existsSync(BUNDLED_ICON_PATH)) {
      const dockIcon = nativeImage.createFromPath(BUNDLED_ICON_PATH);
      if (!dockIcon.isEmpty()) {
        app.dock?.setIcon(dockIcon);
      }
    }

    app.on("browser-window-created", (_event, window) => {
      optimizer.watchWindowShortcuts(window);
    });

    cleanupIpc = registerIpcHandlers({
      serverManager,
      daemonManager,
      getMainWindow: () => mainWindow,
    });
    cleanupBrowserIpc = registerBrowserIpc(browserManager, browserHostBridge!);

    let serverWasManagedBeforeInstall = false;
    updaterHandle = setupAutoUpdater({
      getWindows: () => BrowserWindow.getAllWindows(),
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

    // Ensure local server is healthy (or attach to existing one) before opening window.
    await serverManager.ensureStarted();
    // Register as the server's browser host (reconnects with backoff until the app quits).
    browserHostBridge?.start();

    createMainWindow();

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
      app.quit();
    }
  });

  app.on("will-quit", () => {
    updaterHandle?.dispose();
    updaterHandle = null;
  });

  app.on("before-quit", (event) => {
    if (isQuitting) return;
    isQuitting = true;
    saveMainWindowState();
    event.preventDefault();
    cleanupIpc?.();
    cleanupIpc = null;
    cleanupBrowserIpc?.();
    cleanupBrowserIpc = null;
    browserHostBridge?.stop();
    browserManager.dispose();
    void Promise.allSettled([daemonManager.stop(), serverManager.stop()]).finally(
      () => {
        app.quit();
      },
    );
  });
}
