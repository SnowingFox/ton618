import { app } from "electron";
import { spawn, type ChildProcess } from "node:child_process";
import { accessSync, constants as fsConstants } from "node:fs";
import { hostname } from "node:os";
import { join, resolve } from "node:path";
import type { DaemonStatus } from "../shared/ipc-types";

const STOP_GRACE_MS = 2_000;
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

export class DaemonManager {
  private readonly defaultServerWsUrl: string;
  private readonly listeners = new Set<(status: DaemonStatus) => void>();

  private child: ChildProcess | null = null;
  private status: DaemonStatus;
  private stopping = false;
  private activeNodeToken: string | undefined = undefined;

  constructor(wsBaseUrl: string) {
    const clean = wsBaseUrl.replace(/\/+$/, "");
    this.defaultServerWsUrl = clean.endsWith("/ws/nodes")
      ? clean
      : `${clean}/ws/nodes`;
    this.status = {
      running: false,
      connected: false,
      serverWsUrl: this.defaultServerWsUrl,
      binaryFound: this.findDaemonBinary() !== null,
    };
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
      candidates.push(resolve(app.getAppPath(), "../../server/bin", binName));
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

  async connectRemote(
    wsUrl: string,
    nodeToken: string,
    options?: { nodeId?: string; workspaceId?: string },
  ): Promise<DaemonStatus> {
    return this.start({
      wsUrl,
      nodeToken,
      ...(options?.nodeId ? { nodeId: options.nodeId } : {}),
      ...(options?.workspaceId ? { workspaceId: options.workspaceId } : {}),
    });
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
      await this.stop();
    }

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
        if (this.child === child) {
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

  async stop(): Promise<DaemonStatus> {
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
