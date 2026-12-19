/**
 * BrowserManager: the browser that lives in the galaxia desktop app.
 *
 * Each tab is an Electron WebContentsView in its own session partition
 * (`persist:ton618-browser`), driven over CDP through `webContents.debugger`. Tabs live in a
 * hidden "parking" window while no thread view shows them, so they keep a real viewport and
 * keep painting: agents can snapshot, click and screenshot tabs nobody is looking at. When a
 * thread view shows a tab, the renderer reports the placeholder's bounds and the view moves
 * onto the main window at exactly that spot; hiding it moves it back to the parking window.
 *
 * Requests arrive from the server (`galaxia browser ...` -> /api/browser -> /ws/browser-host,
 * see host-bridge.ts) and from the renderer over IPC (see ipc.ts).
 */
import { randomBytes } from "node:crypto";
import {
  BaseWindow,
  WebContentsView,
  session as electronSession,
  type BrowserWindow,
  type Session,
  type WebContents,
} from "electron";
import type { BrowserViewPlacement } from "../../shared/ipc-types";
import * as cmd from "./commands";
import { delay, withTimeout, type CdpTab } from "./commands";
import type { SnapshotRef } from "./snapshot";
import { BrowserCommandError, type BrowserTabInfo, type ConsoleEntry } from "./types";
import { BrowserUrlError, isAllowedUrl, normalizeBrowserUrl, type UrlPolicy } from "./url";

export const BROWSER_PARTITION = "persist:ton618-browser";
const PARKED_WIDTH = 1280;
const PARKED_HEIGHT = 800;
const MAX_CONSOLE_ENTRIES = 500;
const NAV_TIMEOUT_MS = 25_000;
const MAX_TABS = 40;

type Args = Record<string, unknown>;

function newTabId(existing: Set<string>): string {
  for (;;) {
    const id = `t${randomBytes(5).toString("hex").slice(0, 7)}`;
    if (!existing.has(id)) return id;
  }
}

class Tab implements CdpTab {
  readonly view: WebContentsView;
  readonly createdAt = new Date().toISOString();
  refs = new Map<string, SnapshotRef>();
  console: ConsoleEntry[] = [];
  lastLoadError: string | undefined;
  /** Window the view is attached to right now (parking or a main window). */
  host: BaseWindow | null = null;
  private navCount = 0;
  private queue: Promise<unknown> = Promise.resolve();
  private attached = false;

  constructor(
    readonly id: string,
    readonly threadId: string | undefined,
    ses: Session,
  ) {
    // Agent-driven pages: own session, no preload (so no access to app IPC), no Node, full
    // Chromium sandbox and web security (TON-115).
    this.view = new WebContentsView({
      webPreferences: {
        session: ses,
        sandbox: true,
        contextIsolation: true,
        nodeIntegration: false,
        nodeIntegrationInSubFrames: false,
        nodeIntegrationInWorker: false,
        webSecurity: true,
        allowRunningInsecureContent: false,
        webviewTag: false,
        navigateOnDragDrop: false,
        safeDialogs: true,
        backgroundThrottling: false,
        spellcheck: false,
      },
    });
    this.view.setBackgroundColor("#ffffff");
  }

  get webContents(): WebContents {
    return this.view.webContents;
  }

  get destroyed(): boolean {
    return this.webContents.isDestroyed();
  }

  viewportSize(): { width: number; height: number } {
    const { width, height } = this.view.getBounds();
    return { width: width || PARKED_WIDTH, height: height || PARKED_HEIGHT };
  }

  navigationCount(): number {
    return this.navCount;
  }

  /** Set by the manager: the parking window, to tell parked from shown. */
  parkingHost: BaseWindow | null = null;

  isParked(): boolean {
    return this.host === null || this.host === this.parkingHost;
  }

  noteNavigation(): void {
    this.navCount += 1;
    this.refs = new Map();
  }

  pushConsole(entry: Omit<ConsoleEntry, "ts">): void {
    this.console.push({ ...entry, ts: new Date().toISOString() });
    if (this.console.length > MAX_CONSOLE_ENTRIES) {
      this.console.splice(0, this.console.length - MAX_CONSOLE_ENTRIES);
    }
  }

  /** Run commands on this tab one at a time so input events never interleave. */
  enqueue<T>(fn: () => Promise<T>): Promise<T> {
    const run = this.queue.then(fn, fn);
    this.queue = run.catch(() => undefined);
    return run;
  }

  private ensureDebugger(): void {
    if (this.attached && this.webContents.debugger.isAttached()) return;
    const dbg = this.webContents.debugger;
    if (!dbg.isAttached()) {
      try {
        dbg.attach("1.3");
      } catch (err) {
        throw new BrowserCommandError(
          "browser_error",
          `cannot attach to the tab's debugger (is DevTools open on it?): ${err instanceof Error ? err.message : String(err)}`,
        );
      }
    }
    if (!this.attached) {
      this.attached = true;
      dbg.on("detach", () => {
        this.attached = false;
      });
      dbg.on("message", (_event, method, params) => {
        if (method === "Page.javascriptDialogOpening") {
          // A blocking alert/confirm/prompt would freeze every later CDP call: answer it
          // (alert/beforeunload accepted, confirm/prompt dismissed) and log it.
          const p = params as { type?: string; message?: string };
          const accept = p.type === "alert" || p.type === "beforeunload";
          this.pushConsole({ level: "info", text: `[dialog ${p.type ?? "?"}] ${p.message ?? ""} (${accept ? "accepted" : "dismissed"})` });
          void dbg.sendCommand("Page.handleJavaScriptDialog", { accept }).catch(() => undefined);
        }
      });
      void dbg.sendCommand("Page.enable").catch(() => undefined);
    }
  }

  async send<T = unknown>(method: string, params: Record<string, unknown> = {}, timeoutMs = cmd.CDP_TIMEOUT_MS): Promise<T> {
    if (this.destroyed) throw new BrowserCommandError("tab_not_found", `tab ${this.id} is closed`);
    this.ensureDebugger();
    return withTimeout(this.webContents.debugger.sendCommand(method, params) as Promise<T>, timeoutMs, method);
  }

  waitForLoad(timeoutMs: number): Promise<{ timedOut: boolean; error?: string }> {
    const wc = this.webContents;
    if (this.destroyed || !wc.isLoading()) {
      return Promise.resolve({ timedOut: false, error: this.lastLoadError });
    }
    return new Promise((resolve) => {
      let done = false;
      const finish = (result: { timedOut: boolean; error?: string }) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        wc.removeListener("did-stop-loading", onStop);
        resolve(result);
      };
      const onStop = () => finish({ timedOut: false, error: this.lastLoadError });
      const timer = setTimeout(() => finish({ timedOut: true }), timeoutMs);
      wc.on("did-stop-loading", onStop);
    });
  }

  info(): BrowserTabInfo {
    const wc = this.webContents;
    if (this.destroyed) {
      return { tabId: this.id, threadId: this.threadId, url: "", title: "", loading: false, createdAt: this.createdAt };
    }
    const url = wc.getURL();
    return {
      tabId: this.id,
      ...(this.threadId ? { threadId: this.threadId } : {}),
      url,
      title: wc.getTitle() === url ? "" : wc.getTitle(),
      loading: wc.isLoading(),
      canGoBack: wc.navigationHistory.canGoBack(),
      canGoForward: wc.navigationHistory.canGoForward(),
      createdAt: this.createdAt,
    };
  }
}

export interface BrowserManagerOptions {
  /** Called (debounced) whenever the tab list or a tab's url/title/loading changes. */
  onTabsChanged?: (tabs: BrowserTabInfo[]) => void;
  /** Opens a URL in the system browser (for downloads and refused schemes). */
  openExternal?: (url: string) => void;
}

export class BrowserManager {
  private readonly tabs = new Map<string, Tab>();
  private parking: BaseWindow | null = null;
  private ses: Session | null = null;
  /** The tab shown over each main window's placeholder. */
  private readonly shown = new Map<BaseWindow, Tab>();
  private readonly urlPolicy: UrlPolicy = {
    allowFile: ["1", "true", "yes"].includes((process.env.GALAXIA_BROWSER_ALLOW_FILE ?? "").toLowerCase()),
  };
  private emitTimer: ReturnType<typeof setTimeout> | null = null;
  private disposed = false;

  constructor(private readonly options: BrowserManagerOptions = {}) {}

  // --- lifecycle ---

  private session(): Session {
    if (this.ses) return this.ses;
    const ses = electronSession.fromPartition(BROWSER_PARTITION);
    // Agents drive this browser unattended: no camera, mic, geolocation or notifications.
    ses.setPermissionRequestHandler((_wc, permission, callback) => {
      callback(permission === "fullscreen" || permission === "clipboard-sanitized-write");
    });
    ses.setPermissionCheckHandler((_wc, permission) => permission === "fullscreen" || permission === "clipboard-sanitized-write");
    // No device pickers (USB, HID, serial, Bluetooth) for agent pages.
    ses.setDevicePermissionHandler(() => false);
    ses.on("select-hid-device", (event, _details, callback) => {
      event.preventDefault();
      callback("");
    });
    ses.on("select-serial-port", (event, _ports, _wc, callback) => {
      event.preventDefault();
      callback("");
    });
    ses.on("select-usb-device", (event, _details, callback) => {
      event.preventDefault();
      callback();
    });
    // Agent pages never get a preload, whatever registers one on this session later.
    for (const script of ses.getPreloadScripts()) ses.unregisterPreloadScript(script.id);
    ses.on("will-download", (event, item, wc) => {
      event.preventDefault();
      const tab = [...this.tabs.values()].find((t) => !t.destroyed && t.webContents === wc);
      tab?.pushConsole({ level: "warning", text: `[download blocked] ${item.getFilename()} (${item.getURL()})` });
    });
    this.ses = ses;
    return ses;
  }

  private parkingWindow(): BaseWindow {
    if (this.parking && !this.parking.isDestroyed()) return this.parking;
    this.parking = new BaseWindow({
      show: false,
      width: PARKED_WIDTH,
      height: PARKED_HEIGHT,
      focusable: false,
      skipTaskbar: true,
      title: "galaxia browser host",
    });
    this.parking.on("closed", () => {
      this.parking = null;
    });
    return this.parking;
  }

  dispose(): void {
    this.disposed = true;
    if (this.emitTimer) clearTimeout(this.emitTimer);
    for (const tab of this.tabs.values()) this.destroyTab(tab);
    this.tabs.clear();
    this.shown.clear();
    if (this.parking && !this.parking.isDestroyed()) this.parking.destroy();
    this.parking = null;
  }

  // --- tab list ---

  list(): BrowserTabInfo[] {
    return [...this.tabs.values()].filter((t) => !t.destroyed).map((t) => t.info());
  }

  private scheduleEmit(): void {
    if (this.disposed || !this.options.onTabsChanged) return;
    if (this.emitTimer) return;
    this.emitTimer = setTimeout(() => {
      this.emitTimer = null;
      this.options.onTabsChanged?.(this.list());
    }, 80);
  }

  private getTab(tabId: string | undefined): Tab {
    const id = (tabId ?? "").trim();
    if (!id) throw new BrowserCommandError("invalid_args", "a tab id is required");
    const tab = this.tabs.get(id);
    if (!tab || tab.destroyed) {
      throw new BrowserCommandError("tab_not_found", `no browser tab ${id} (run \`galaxia browser tabs\`)`);
    }
    return tab;
  }

  // --- open / close ---

  async open(input: { threadId?: string; url?: string; wait?: boolean }): Promise<BrowserTabInfo & { loadError?: string }> {
    const url = normalizeBrowserUrl(input.url, this.urlPolicy);
    if (this.tabs.size >= MAX_TABS) {
      throw new BrowserCommandError("invalid_args", `too many browser tabs (${MAX_TABS}); close some with \`galaxia browser close <tabId>\``);
    }
    const id = newTabId(new Set(this.tabs.keys()));
    const threadId = input.threadId?.trim() || undefined;
    const tab = new Tab(id, threadId, this.session());
    this.tabs.set(id, tab);
    this.wireTab(tab);
    this.park(tab);
    this.scheduleEmit();

    const loadError = await this.load(tab, url, input.wait !== false);
    return { ...tab.info(), ...(loadError ? { loadError } : {}) };
  }

  close(tabId: string): { tabId: string; closed: true } {
    const tab = this.getTab(tabId);
    this.destroyTab(tab);
    this.tabs.delete(tab.id);
    this.scheduleEmit();
    return { tabId: tab.id, closed: true };
  }

  private destroyTab(tab: Tab): void {
    for (const [win, shown] of this.shown) {
      if (shown === tab) this.shown.delete(win);
    }
    this.detachView(tab);
    if (!tab.destroyed) {
      try {
        if (tab.webContents.debugger.isAttached()) tab.webContents.debugger.detach();
      } catch {
        // Already detached.
      }
      tab.webContents.close();
    }
  }

  private wireTab(tab: Tab): void {
    const wc = tab.webContents;
    const changed = () => this.scheduleEmit();
    wc.on("did-start-loading", changed);
    wc.on("did-stop-loading", changed);
    wc.on("page-title-updated", changed);
    wc.on("did-navigate-in-page", changed);
    wc.on("did-navigate", () => {
      tab.lastLoadError = undefined;
      changed();
    });
    wc.on("did-start-navigation", (details) => {
      if (details.isMainFrame && !details.isSameDocument) tab.noteNavigation();
    });
    wc.on("did-fail-load", (_event, errorCode, errorDescription, validatedURL, isMainFrame) => {
      if (!isMainFrame || errorCode === -3) return; // -3 ERR_ABORTED: superseded navigation
      tab.lastLoadError = `${errorDescription} (${errorCode}) loading ${validatedURL}`;
      changed();
    });
    wc.on("console-message", (event) => {
      const e = event as unknown as { message?: string; level?: string; lineNumber?: number; sourceId?: string };
      tab.pushConsole({ level: e.level ?? "info", text: e.message ?? "", source: e.sourceId || undefined, line: e.lineNumber || undefined });
    });
    wc.on("render-process-gone", (_event, details) => {
      tab.pushConsole({ level: "error", text: `[crashed] renderer ${details.reason}; reload the tab` });
      changed();
    });
    wc.on("will-navigate", (event, url) => {
      if (!isAllowedUrl(url, this.urlPolicy)) {
        event.preventDefault();
        tab.pushConsole({ level: "warning", text: `[navigation blocked] ${url}` });
      }
    });
    wc.on("will-redirect", (event, url) => {
      if (!isAllowedUrl(url, this.urlPolicy)) event.preventDefault();
    });
    // Popups and target=_blank links open as new tabs of the same thread.
    wc.setWindowOpenHandler(({ url }) => {
      if (isAllowedUrl(url, this.urlPolicy) && !this.disposed) {
        void this.open({ threadId: tab.threadId, url, wait: false }).catch(() => undefined);
      }
      return { action: "deny" };
    });
  }

  /** Load a URL; returns an error message when the main document failed to load. */
  private async load(tab: Tab, url: string, wait: boolean, timeoutMs = NAV_TIMEOUT_MS): Promise<string | undefined> {
    tab.lastLoadError = undefined;
    const loading = tab.webContents.loadURL(url).then(
      () => undefined,
      (err: unknown) => {
        const message = err instanceof Error ? err.message : String(err);
        if (/ERR_ABORTED|\(-3\)/.test(message)) return undefined; // replaced by a redirect/new nav
        return tab.lastLoadError ?? message;
      },
    );
    if (!wait) {
      void loading;
      return undefined;
    }
    let timer: ReturnType<typeof setTimeout> | undefined;
    const result = await Promise.race([
      loading,
      new Promise<undefined>((resolve) => {
        timer = setTimeout(() => resolve(undefined), timeoutMs);
      }),
    ]);
    clearTimeout(timer);
    return result;
  }

  // --- placement over the renderer ---

  /** Attach a tab to the hidden parking window (keeps a real viewport while not shown). */
  private park(tab: Tab): void {
    if (tab.destroyed) return;
    const parking = this.parkingWindow();
    if (tab.host === parking) return;
    this.detachView(tab);
    parking.contentView.addChildView(tab.view);
    tab.view.setBounds({ x: 0, y: 0, width: PARKED_WIDTH, height: PARKED_HEIGHT });
    tab.host = parking;
    tab.parkingHost = parking;
  }

  private detachView(tab: Tab): void {
    const host = tab.host;
    tab.host = null;
    if (!host || host.isDestroyed()) return;
    try {
      host.contentView.removeChildView(tab.view);
    } catch {
      // View or window already gone.
    }
  }

  /** Show `placement.tabId` over the renderer placeholder of `win`, or park what it shows. */
  place(win: BrowserWindow, placement: BrowserViewPlacement): void {
    if (this.disposed || win.isDestroyed()) return;
    const current = this.shown.get(win);
    const wanted = placement.tabId ? this.tabs.get(placement.tabId) : undefined;
    const bounds = placement.bounds;
    const show =
      placement.visible && wanted && !wanted.destroyed && bounds && bounds.width >= 1 && bounds.height >= 1;

    if (!show) {
      if (current) {
        this.shown.delete(win);
        this.park(current);
      }
      return;
    }

    if (current && current !== wanted) {
      this.shown.delete(win);
      this.park(current);
    }
    // A tab shows in one window at a time.
    for (const [otherWin, tab] of this.shown) {
      if (tab === wanted && otherWin !== win) this.shown.delete(otherWin);
    }

    const zoom = win.webContents.getZoomFactor() || 1;
    const rect = {
      x: Math.round(bounds.x * zoom),
      y: Math.round(bounds.y * zoom),
      width: Math.max(1, Math.round(bounds.width * zoom)),
      height: Math.max(1, Math.round(bounds.height * zoom)),
    };
    if (wanted.host !== win) {
      this.detachView(wanted);
      win.contentView.addChildView(wanted.view);
      wanted.host = win;
      if (!this.windowsWatched.has(win)) {
        this.windowsWatched.add(win);
        win.once("close", () => this.releaseWindow(win));
      }
    }
    wanted.view.setBounds(rect);
    this.shown.set(win, wanted);
  }

  private readonly windowsWatched = new WeakSet<BaseWindow>();

  /** A main window is closing: park whatever it shows so the tab survives. */
  releaseWindow(win: BaseWindow): void {
    const tab = this.shown.get(win);
    this.shown.delete(win);
    if (tab) this.park(tab);
    for (const t of this.tabs.values()) {
      if (t.host === win) this.park(t);
    }
  }

  // --- commands ---

  /** Navigate without waiting (address bar). */
  navigate(tabId: string, rawUrl: string): BrowserTabInfo {
    const tab = this.getTab(tabId);
    const url = normalizeBrowserUrl(rawUrl, this.urlPolicy);
    void this.load(tab, url, false);
    this.scheduleEmit();
    return tab.info();
  }

  /** Toolbar back/forward/reload/stop (no waiting). */
  nav(tabId: string, action: string): BrowserTabInfo {
    const tab = this.getTab(tabId);
    const wc = tab.webContents;
    switch (action) {
      case "back":
        if (wc.navigationHistory.canGoBack()) wc.navigationHistory.goBack();
        break;
      case "forward":
        if (wc.navigationHistory.canGoForward()) wc.navigationHistory.goForward();
        break;
      case "reload":
        wc.reload();
        break;
      case "stop":
        wc.stop();
        break;
      default:
        throw new BrowserCommandError("invalid_args", `unknown navigation action ${action}`);
    }
    this.scheduleEmit();
    return tab.info();
  }

  /**
   * Execute one host request (`op` from /ws/browser-host). Results are plain JSON values.
   */
  async execute(op: string, tabId: string | undefined, rawArgs: unknown): Promise<unknown> {
    const args: Args = rawArgs && typeof rawArgs === "object" ? (rawArgs as Args) : {};
    switch (op) {
      case "tabs":
        return this.list();
      case "open":
        return this.open({
          threadId: typeof args.threadId === "string" ? args.threadId : undefined,
          url: typeof args.url === "string" ? args.url : undefined,
        });
      case "close":
        return this.close(tabId ?? "");
    }

    const tab = this.getTab(tabId);
    return tab.enqueue(async () => {
      try {
        return await this.runTabCommand(tab, op, args);
      } catch (err) {
        if (err instanceof BrowserUrlError) throw new BrowserCommandError("invalid_args", err.message);
        throw err;
      } finally {
        this.scheduleEmit();
      }
    });
  }

  private async runTabCommand(tab: Tab, op: string, args: Args): Promise<unknown> {
    const wc = tab.webContents;
    const timeoutMs = typeof args.timeoutMs === "number" && args.timeoutMs > 0 ? Math.min(args.timeoutMs, 120_000) : NAV_TIMEOUT_MS;
    switch (op) {
      case "goto": {
        const url = normalizeBrowserUrl(args.url, this.urlPolicy);
        const loadError = await this.load(tab, url, true, timeoutMs);
        return { ...tab.info(), ...(loadError ? { loadError } : {}) };
      }
      case "back":
      case "forward": {
        const can = op === "back" ? wc.navigationHistory.canGoBack() : wc.navigationHistory.canGoForward();
        if (!can) throw new BrowserCommandError("invalid_args", `nothing to go ${op} to`);
        if (op === "back") wc.navigationHistory.goBack();
        else wc.navigationHistory.goForward();
        await delay(100);
        await tab.waitForLoad(timeoutMs);
        return tab.info();
      }
      case "reload": {
        wc.reload();
        await delay(100);
        await tab.waitForLoad(timeoutMs);
        return { ...tab.info(), ...(tab.lastLoadError ? { loadError: tab.lastLoadError } : {}) };
      }
      case "snapshot":
        return cmd.snapshot(tab, args);
      case "click":
        return cmd.click(tab, args);
      case "fill":
        return cmd.fill(tab, args);
      case "type":
        return cmd.typeText(tab, args);
      case "press":
        return cmd.press(tab, args);
      case "scroll":
        return cmd.scroll(tab, args);
      case "read":
        return cmd.read(tab, args);
      case "eval":
        return cmd.evaluate(tab, args);
      case "wait":
        return cmd.wait(tab, args);
      case "console":
        return cmd.consoleEntries(tab, args);
      case "screenshot":
        return cmd.screenshot(tab, args);
      default:
        throw new BrowserCommandError("unknown_command", `unknown browser command ${op}`);
    }
  }
}
