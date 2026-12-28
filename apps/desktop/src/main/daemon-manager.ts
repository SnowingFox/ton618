import { execFile, spawn, type ChildProcess } from "node:child_process";
import {
  accessSync,
  chmodSync,
  constants as fsConstants,
  copyFileSync,
  mkdirSync,
  readFileSync,
  renameSync,
} from "node:fs";
import { homedir, hostname } from "node:os";
import { join, resolve } from "node:path";
import type { DaemonStatus } from "../shared/ipc-types";
import type { CanAdoptNode } from "./daemon-adoption";
import {
  DaemonServiceController,
  SERVICE_LABEL_DEFAULT,
  httpServerUrl,
  sameServerUrl,
  serviceSupported,
  type DaemonServiceReport,
} from "./daemon-service";

interface ElectronAppLike {
  isPackaged?: boolean;
  getAppPath?: () => string;
}

function loadElectronApp(): ElectronAppLike | undefined {
  try {
    // eslint-disable-next-line @typescript-eslint/no-require-imports
    const electron = require("electron") as { app?: ElectronAppLike };
    return electron?.app;
  } catch {
    return undefined;
  }
}

const STOP_GRACE_MS = 2_000;
/** Crash restarts of the in-app daemon: 1s, 2s, 4s ... capped (TON-143). */
const RESTART_BASE_MS = 1_000;
const RESTART_MAX_MS = 30_000;
/** A child that ran this long resets the backoff. */
const RESTART_RESET_AFTER_MS = 60_000;
/** How often the service's state is re-read while the app runs. */
const SERVICE_POLL_MS = 5_000;
const CONNECTED_LOG_RE = /connected as node "([^"]+)"/;
const DISCONNECTED_LOG_RE = /disconnected from .+\((.+)\);/;

function isExecutable(candidate: string): boolean {
  try {
    accessSync(candidate, fsConstants.X_OK);
    return true;
  } catch {
    return false;
  }
}

export interface DaemonStartOptions {
  wsUrl?: string;
  nodeToken?: string;
  nodeId?: string;
  workspaceId?: string;
}

export interface DaemonManagerOptions {
  service?: DaemonServiceController;
  serviceAllowed?: () => boolean;
  findBinary?: () => string | null;
}

export class DaemonManager {
  private readonly defaultServerWsUrl: string;
  private readonly listeners = new Set<(status: DaemonStatus) => void>();

  private child: ChildProcess | null = null;
  private status: DaemonStatus;
  private stopping = false;
  private activeNodeToken: string | undefined = undefined;
  private lastStart: DaemonStartOptions | null = null;
  private restartTimer: ReturnType<typeof setTimeout> | null = null;
  private restartAttempts = 0;
  private childStartedAt = 0;

  // TON-143: remote mode hands the device to the background service.
  private readonly service: DaemonServiceController;
  private readonly serviceAllowedOverride?: () => boolean;
  private readonly findBinaryOverride?: () => string | null;
  private serviceMode = false;
  private activeServiceServerUrl: string | undefined = undefined;
  private servicePoll: ReturnType<typeof setInterval> | null = null;
  private stableBinary: string | null = null;

  constructor(wsBaseUrl: string, options: DaemonManagerOptions = {}) {
    const clean = wsBaseUrl.replace(/\/+$/, "");
    this.defaultServerWsUrl = clean.endsWith("/ws/nodes")
      ? clean
      : `${clean}/ws/nodes`;
    this.serviceAllowedOverride = options.serviceAllowed;
    this.findBinaryOverride = options.findBinary;
    this.status = {
      running: false,
      connected: false,
      serverWsUrl: this.defaultServerWsUrl,
      binaryFound: this.findDaemonBinary() !== null,
    };
    this.service =
      options.service ??
      new DaemonServiceController({ findBinary: () => this.serviceBinary() });
  }

  /**
   * The background service is used by packaged apps on macOS/Linux (and dev runs that opt in
   * with TON618_DESKTOP_SERVICE=1, e.g. with a test TON618_SERVICE_LABEL), never by a plain
   * `electron-vite dev` run, which must not take over the computer's real service.
   */
  private serviceAllowed(): boolean {
    if (this.serviceAllowedOverride) return this.serviceAllowedOverride();
    if (!serviceSupported()) return false;
    let packaged = false;
    try {
      packaged = Boolean(loadElectronApp()?.isPackaged);
    } catch {
      packaged = false;
    }
    return (packaged || process.env.TON618_DESKTOP_SERVICE === "1") && this.serviceBinary() !== null;
  }

  /**
   * The binary the service runs: a copy at ~/.ton618/bin/ton618-daemon, refreshed from the app
   * bundle when it differs. The bundle path is not stable (an AppImage mount disappears when the
   * app quits, a translocated or trashed .app moves), and refreshing the copy is how a desktop
   * update upgrades the service (the daemon restarts on the new file once idle).
   */
  private serviceBinary(): string | null {
    if (this.stableBinary) return this.stableBinary;
    const bundled = this.findDaemonBinary();
    if (!bundled) return null;
    let packaged = false;
    try {
      packaged = Boolean(loadElectronApp()?.isPackaged);
    } catch {
      packaged = false;
    }
    if (!packaged) return bundled;
    // A build with its own service label (TON-190) keeps its own copy, so two installed apps of
    // different versions never swap each other's daemon binary.
    const label = process.env.TON618_SERVICE_LABEL?.trim();
    const dir =
      label && label !== SERVICE_LABEL_DEFAULT
        ? join(homedir(), ".ton618", "bin", label)
        : join(homedir(), ".ton618", "bin");
    const stable = join(dir, process.platform === "win32" ? "ton618-daemon.exe" : "ton618-daemon");
    try {
      const want = readFileSync(bundled);
      let have: Buffer | null = null;
      try {
        have = readFileSync(stable);
      } catch {
        have = null;
      }
      if (!have || !have.equals(want)) {
        mkdirSync(dir, { recursive: true, mode: 0o755 });
        const tmp = `${stable}.${process.pid}.tmp`;
        copyFileSync(bundled, tmp);
        chmodSync(tmp, 0o755);
        renameSync(tmp, stable);
        if (process.platform === "darwin") {
          execFile("xattr", ["-d", "com.apple.quarantine", stable], () => undefined);
        }
      }
      // Synced once per app run (the bundle does not change while the app runs).
      this.stableBinary = stable;
      return stable;
    } catch (err) {
      console.warn("[ton618:daemon] could not copy ton618-daemon for the service:", err);
      return null;
    }
  }

  /** Whether this computer's device runs as the background service (remote mode). */
  isServiceMode(): boolean {
    return this.serviceMode;
  }

  onStatus(listener: (status: DaemonStatus) => void): () => void {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  }

  getStatus(): DaemonStatus {
    return {
      ...this.status,
      binaryFound: this.findDaemonBinary() !== null,
    };
  }

  private emit(patch: Partial<DaemonStatus>): DaemonStatus {
    this.status = {
      ...this.status,
      ...patch,
    };
    const snapshot = this.getStatus();
    for (const listener of this.listeners) {
      try {
        listener(snapshot);
      } catch {
        // Ignore individual listener failures
      }
    }
    return snapshot;
  }

  private findDaemonBinary(): string | null {
    if (this.findBinaryOverride) return this.findBinaryOverride();
    const binName =
      process.platform === "win32" ? "ton618-daemon.exe" : "ton618-daemon";
    const candidates: string[] = [];

    if (process.env.TON618_DAEMON_BIN?.trim()) {
      candidates.push(process.env.TON618_DAEMON_BIN.trim());
    }
    if (process.resourcesPath) {
      candidates.push(join(process.resourcesPath, "bin", binName));
    }
    candidates.push(resolve(__dirname, "../../../../server/bin", binName));
    try {
      const appPath = loadElectronApp()?.getAppPath?.();
      if (appPath) candidates.push(resolve(appPath, "../../server/bin", binName));
    } catch {
      // app.getAppPath() may fail before ready in tests
    }
    candidates.push(resolve(process.cwd(), "server/bin", binName));
    candidates.push(resolve(process.cwd(), "../../server/bin", binName));

    for (const candidate of candidates) {
      if (isExecutable(candidate)) {
        return candidate;
      }
    }
    return null;
  }

  private resolveTargetWsUrl(serverWsUrl?: string): string {
    const trimmed = serverWsUrl?.trim();
    if (!trimmed) return this.defaultServerWsUrl;
    const normalized = trimmed
      .replace(/^http:\/\//i, "ws://")
      .replace(/^https:\/\//i, "wss://")
      .replace(/\/+$/, "");
    return normalized.endsWith("/ws/nodes")
      ? normalized
      : `${normalized}/ws/nodes`;
  }

  /**
   * Keep this computer connected to a remote server as its device. On macOS and Linux the device
   * runs as the per-user background service (adopting one the CLI installed for the same
   * server), so it stays online with the window closed, after a crash and after a reboot. When
   * the service can't be used (another server's pairing, no launchd/systemd, no binary path) it
   * falls back to a supervised child that runs while the app does.
   */
  async connectRemote(
    wsUrl: string,
    nodeToken: string,
    options?: { nodeId?: string; workspaceId?: string; canAdopt?: CanAdoptNode },
  ): Promise<DaemonStatus> {
    const childOpts: DaemonStartOptions = {
      wsUrl,
      nodeToken,
      ...(options?.nodeId ? { nodeId: options.nodeId } : {}),
      ...(options?.workspaceId ? { workspaceId: options.workspaceId } : {}),
    };
    if (options?.nodeId && this.serviceAllowed()) {
      const viaService = await this.connectViaService(
        wsUrl,
        nodeToken,
        options.nodeId,
        options.canAdopt,
      );
      if (viaService) return viaService;
    }
    return this.start(childOpts);
  }

  private serviceTargetUrl(serverUrl?: string): string | undefined {
    const trimmed = serverUrl?.trim();
    if (trimmed) return trimmed;
    if (this.activeServiceServerUrl) return this.activeServiceServerUrl;
    if (this.status.serverWsUrl && this.status.serverWsUrl !== this.defaultServerWsUrl) {
      return this.status.serverWsUrl;
    }
    return undefined;
  }

  /**
   * Adopt a background service the CLI installed for `wsUrl`'s server (`ton618-daemon pair`):
   * this computer already is a device there, so the desktop must not add a second one or run a
   * second daemon. Starts the service if it was stopped. Returns its node id, or null.
   */
  async adoptExisting(
    wsUrl: string,
    canAdopt?: CanAdoptNode,
  ): Promise<{ nodeId: string } | null> {
    if (!this.serviceAllowed()) return null;
    if (typeof canAdopt !== "function") return null;
    const targetWsUrl = this.resolveTargetWsUrl(wsUrl);
    const report = await this.service.status(targetWsUrl);
    if (!report?.paired || !report.nodeId || report.managedBy === "desktop") return null;
    if (!sameServerUrl(report.server, targetWsUrl)) return null;
    // Only a device of the signed-in person (someone else may have paired this computer).
    if (!(await canAdopt(report.nodeId))) return null;
    // A service someone stopped on purpose (`ton618-daemon stop`) stays stopped; only one that
    // was never installed as a service is started here.
    if (!report.serviceStatus.installed) {
      await this.service.start(targetWsUrl);
    }
    await this.stopChild();
    this.serviceMode = true;
    this.activeServiceServerUrl = targetWsUrl;
    this.startServicePoll();
    this.applyReport(await this.service.status(targetWsUrl), targetWsUrl);
    return { nodeId: report.nodeId };
  }

  private async connectViaService(
    wsUrl: string,
    nodeToken: string,
    nodeId: string,
    canAdopt?: CanAdoptNode,
  ): Promise<DaemonStatus | null> {
    const targetWsUrl = this.resolveTargetWsUrl(wsUrl);
    const serverUrl = httpServerUrl(targetWsUrl);
    const result = await this.service.install({
      serverUrl,
      nodeId,
      nodeToken,
      name: hostname() || "Desktop",
    });
    if (!result.ok) {
      if (result.pairedElsewhere && canAdopt) {
        // The CLI paired this computer: adopt it only when it is the same server AND
        // canAdopt confirms the device belongs to (or is shared with) the signed-in user.
        const adopted = await this.adoptExisting(wsUrl, canAdopt);
        if (adopted) return this.getStatus();
      }
      console.warn(
        `[ton618:daemon] background service not used: ${result.error ?? "unknown error"}`,
      );
      return null;
    }
    // A child from an earlier start (local mode) must not run next to the service.
    await this.stopChild();
    this.serviceMode = true;
    this.activeServiceServerUrl = targetWsUrl;
    this.startServicePoll();
    return this.applyReport(result.report, targetWsUrl);
  }

  private startServicePoll(): void {
    if (this.servicePoll) return;
    this.servicePoll = setInterval(() => {
      void this.refreshService();
    }, SERVICE_POLL_MS);
    this.servicePoll.unref?.();
  }

  private stopServicePoll(): void {
    if (this.servicePoll) clearInterval(this.servicePoll);
    this.servicePoll = null;
  }

  private async refreshService(): Promise<void> {
    if (!this.serviceMode) return;
    const target = this.serviceTargetUrl();
    const report = await this.service.status(target);
    this.applyReport(report, this.status.serverWsUrl);
  }

  private applyReport(report: DaemonServiceReport | null, serverWsUrl?: string): DaemonStatus {
    const d = report?.daemon;
    const running = Boolean(d) || Boolean(report?.serviceStatus.running);
    return this.emit({
      running,
      connected: Boolean(d?.connected),
      ...(d?.nodeId || report?.nodeId ? { nodeId: d?.nodeId ?? report?.nodeId } : {}),
      ...(d?.version ? { version: d.version } : {}),
      pid: d?.pid ?? report?.serviceStatus.pid,
      ...(serverWsUrl ? { serverWsUrl } : {}),
      binaryFound: true,
      error: d?.connected
        ? undefined
        : (d?.lastError ?? (running ? undefined : "The background service is stopped")),
    });
  }

  /**
   * The app is quitting and the person chose to take the device offline (or signed out):
   * stop the service and keep it stopped until the app starts it again.
   */
  async stopService(serverUrl?: string): Promise<void> {
    const target = this.serviceTargetUrl(serverUrl);
    if (!this.serviceMode || target) {
      const report = await this.service.status(target);
      if (!report?.paired || !report.serviceStatus.installed) return;
      if (target && !sameServerUrl(report.server, target)) return;
      if (!this.serviceMode && report.managedBy !== "desktop") return;
    }
    this.stopServicePoll();
    await this.service.stop(target);
    this.serviceMode = false;
    this.activeServiceServerUrl = undefined;
    this.emit({ running: false, connected: false, pid: undefined, error: undefined });
  }

  /** Sign-out: remove the service and the desktop's saved pairing (never a CLI pairing). */
  async removeService(serverUrl?: string): Promise<void> {
    this.stopServicePoll();
    const target = this.serviceTargetUrl(serverUrl);
    const report = await this.service.status(target);
    if (
      report?.paired &&
      report.managedBy === "desktop" &&
      (!target || sameServerUrl(report.server, target))
    ) {
      await this.service.uninstall(target);
    }
    this.serviceMode = false;
    this.activeServiceServerUrl = undefined;
  }

  /** Whether the background service runs a pairing with `wsUrl`'s server (for adoption checks). */
  async serviceServes(wsUrl: string): Promise<boolean> {
    const report = await this.service.status(wsUrl);
    return Boolean(report?.paired && sameServerUrl(report.server, wsUrl));
  }

  async start(
    serverWsUrlOrOptions?: string | DaemonStartOptions,
  ): Promise<DaemonStatus> {
    const opts: DaemonStartOptions =
      typeof serverWsUrlOrOptions === "string"
        ? { wsUrl: serverWsUrlOrOptions }
        : (serverWsUrlOrOptions ?? {});
    const targetUrl = this.resolveTargetWsUrl(opts.wsUrl);
    const nodeToken = opts.nodeToken?.trim() || undefined;

    if (
      this.child &&
      this.child.exitCode === null &&
      !this.child.killed &&
      this.status.serverWsUrl === targetUrl &&
      this.activeNodeToken === nodeToken
    ) {
      return this.getStatus();
    }

    if (this.child) {
      await this.stopChild();
    }
    this.lastStart = opts;

    const binaryPath = this.findDaemonBinary();
    if (!binaryPath) {
      return this.emit({
        running: false,
        connected: false,
        pid: undefined,
        serverWsUrl: targetUrl,
        binaryFound: false,
        error:
          "ton618-daemon binary not found. Run `make build-server` to build local binaries.",
      });
    }

    this.stopping = false;
    const hostName = hostname() || "desktop";
    const env: NodeJS.ProcessEnv = { ...process.env };
    // Never pass node tokens on the command line (visible in process listings).
    if (nodeToken) {
      env.TON618_NODE_TOKEN = nodeToken;
    } else {
      delete env.TON618_NODE_TOKEN;
    }
    if (opts.nodeId?.trim()) {
      env.TON618_NODE_ID = opts.nodeId.trim();
    } else {
      delete env.TON618_NODE_ID;
    }
    // A device token means this is the computer's device run in-app (fallback): report it.
    if (nodeToken) {
      env.TON618_NODE_KIND = env.TON618_NODE_KIND || "device";
    }

    const args = ["--server", targetUrl, "--name", hostName];
    if (opts.workspaceId?.trim()) {
      args.push("--workspace", opts.workspaceId.trim());
    }

    try {
      const child = spawn(binaryPath, args, {
        env,
        stdio: ["ignore", "pipe", "pipe"],
        windowsHide: true,
      });

      this.child = child;
      this.childStartedAt = Date.now();
      this.activeNodeToken = nodeToken;
      this.emit({
        running: true,
        connected: false,
        ...(opts.nodeId?.trim() ? { nodeId: opts.nodeId.trim() } : {}),
        pid: child.pid,
        serverWsUrl: targetUrl,
        binaryFound: true,
        error: undefined,
      });

      child.stderr?.setEncoding("utf8");
      child.stderr?.on("data", (chunk: string) => {
        for (const rawLine of chunk.split(/\r?\n/)) {
          const line = rawLine.trim();
          if (!line) continue;
          const connectedMatch = CONNECTED_LOG_RE.exec(line);
          if (connectedMatch) {
            this.emit({
              running: true,
              connected: true,
              nodeId: connectedMatch[1],
              error: undefined,
            });
            continue;
          }
          const disconnectedMatch = DISCONNECTED_LOG_RE.exec(line);
          if (disconnectedMatch) {
            this.emit({
              running: true,
              connected: false,
              error: disconnectedMatch[1],
            });
          }
        }
      });

      child.on("error", (err) => {
        this.emit({
          running: false,
          connected: false,
          pid: undefined,
          error: err.message,
        });
      });

      child.on("exit", (code, signal) => {
        const wasCurrent = this.child === child;
        if (wasCurrent) {
          this.child = null;
          this.activeNodeToken = undefined;
        }
        const error = this.stopping
          ? undefined
          : code != null && code !== 0
            ? `ton618-daemon exited with code ${code}`
            : signal
              ? `ton618-daemon terminated by ${signal}`
              : undefined;
        this.emit({
          running: false,
          connected: false,
          pid: undefined,
          error,
        });
        // TON-143: an exit nobody asked for is restarted with backoff.
        if (wasCurrent && !this.stopping) {
          this.scheduleRestart();
        }
      });

      return this.getStatus();
    } catch (err) {
      this.child = null;
      this.activeNodeToken = undefined;
      return this.emit({
        running: false,
        connected: false,
        pid: undefined,
        serverWsUrl: targetUrl,
        error: err instanceof Error ? err.message : String(err),
      });
    }
  }

  private scheduleRestart(): void {
    if (this.restartTimer || !this.lastStart) return;
    if (Date.now() - this.childStartedAt > RESTART_RESET_AFTER_MS) {
      this.restartAttempts = 0;
    }
    const delay = Math.min(RESTART_BASE_MS * 2 ** this.restartAttempts, RESTART_MAX_MS);
    this.restartAttempts += 1;
    const opts = this.lastStart;
    this.restartTimer = setTimeout(() => {
      this.restartTimer = null;
      if (this.stopping || this.child || !this.lastStart) return;
      console.warn(`[ton618:daemon] restarting ton618-daemon (attempt ${this.restartAttempts})`);
      void this.start(opts);
    }, delay);
    this.restartTimer.unref?.();
  }

  private clearRestart(): void {
    if (this.restartTimer) clearTimeout(this.restartTimer);
    this.restartTimer = null;
    this.restartAttempts = 0;
  }

  /**
   * Stop what this app runs in-process. The background service (remote mode) is left running:
   * the device stays online after the app quits unless stopService() is called.
   */
  async stop(): Promise<DaemonStatus> {
    this.stopServicePoll();
    this.serviceMode = false;
    this.lastStart = null;
    this.clearRestart();
    return this.stopChild();
  }

  private async stopChild(): Promise<DaemonStatus> {
    const child = this.child;
    this.activeNodeToken = undefined;
    if (!child) {
      return this.emit({
        running: false,
        connected: false,
        pid: undefined,
        error: undefined,
      });
    }

    this.stopping = true;
    this.child = null;

    if (child.exitCode === null && !child.killed) {
      await new Promise<void>((resolveStop) => {
        let settled = false;
        const finish = () => {
          if (settled) return;
          settled = true;
          clearTimeout(killTimer);
          resolveStop();
        };

        child.once("exit", finish);
        const killTimer = setTimeout(() => {
          try {
            child.kill("SIGKILL");
          } catch {
            // Process already gone
          }
          finish();
        }, STOP_GRACE_MS);

        try {
          child.kill("SIGTERM");
        } catch {
          finish();
        }
      });
    }

    return this.emit({
      running: false,
      connected: false,
      pid: undefined,
      error: undefined,
    });
  }
}
