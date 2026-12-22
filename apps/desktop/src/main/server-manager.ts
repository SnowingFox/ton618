import { app } from "electron";
import { spawn, type ChildProcess } from "node:child_process";
import { accessSync, constants as fsConstants } from "node:fs";
import { join, resolve } from "node:path";
import type { ServerStatus } from "../shared/ipc-types";

const DEFAULT_API_URL = "http://127.0.0.1:8618";
/** The local database from `make db-up`. The server itself starts on no database it was not given. */
const LOCAL_DATABASE_URL = "postgres://ton618:ton618@127.0.0.1:5438/ton618?sslmode=disable";
const HEALTH_TIMEOUT_MS = 1_500;
/** After a crash the server waits some seconds to be sure that no other one runs the stored turns. */
const STARTUP_WAIT_MS = 20_000;
const STARTUP_POLL_MS = 250;
const STOP_GRACE_MS = 2_000;

function stripTrailingSlashes(url: string): string {
  return url.replace(/\/+$/, "");
}

export function deriveWsBaseUrl(apiBaseUrl: string): string {
  const clean = stripTrailingSlashes(apiBaseUrl);
  if (clean.startsWith("https://")) {
    return `wss://${clean.slice("https://".length)}`;
  }
  if (clean.startsWith("http://")) {
    return `ws://${clean.slice("http://".length)}`;
  }
  return clean;
}

function isLocalApiUrl(url: string): boolean {
  try {
    const { hostname } = new URL(url);
    return (
      hostname === "127.0.0.1" ||
      hostname === "localhost" ||
      hostname === "::1" ||
      hostname === "[::1]" ||
      hostname === "0.0.0.0"
    );
  } catch {
    return false;
  }
}

function deriveListenAddr(url: string): string | null {
  try {
    const parsed = new URL(url);
    if (!isLocalApiUrl(url)) return null;
    const port = parsed.port || (parsed.protocol === "https:" ? "443" : "80");
    const host = parsed.hostname === "localhost" ? "127.0.0.1" : parsed.hostname;
    return `${host}:${port}`;
  } catch {
    return null;
  }
}

function isExecutable(candidate: string): boolean {
  try {
    accessSync(candidate, fsConstants.X_OK);
    return true;
  } catch {
    return false;
  }
}

function delay(ms: number): Promise<void> {
  return new Promise((resolveDelay) => setTimeout(resolveDelay, ms));
}

export class ServerManager {
  readonly apiBaseUrl: string;
  readonly wsBaseUrl: string;

  private child: ChildProcess | null = null;
  private managed = false;
  private running = false;
  private lastError: string | undefined;
  private stopping = false;

  constructor(apiBaseUrl?: string) {
    const raw = (apiBaseUrl ?? process.env.TON618_API_URL ?? DEFAULT_API_URL).trim();
    this.apiBaseUrl = stripTrailingSlashes(raw || DEFAULT_API_URL);
    this.wsBaseUrl = deriveWsBaseUrl(this.apiBaseUrl);
  }

  isManaged(): boolean {
    return this.managed;
  }

  async checkHealth(timeoutMs = HEALTH_TIMEOUT_MS): Promise<boolean> {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
      const response = await fetch(`${this.apiBaseUrl}/api/health`, {
        method: "GET",
        signal: controller.signal,
      });
      return response.ok;
    } catch {
      return false;
    } finally {
      clearTimeout(timer);
    }
  }

  private findServerBinary(): string | null {
    const binName =
      process.platform === "win32" ? "ton618-server.exe" : "ton618-server";
    const candidates: string[] = [];

    if (process.env.TON618_SERVER_BIN?.trim()) {
      candidates.push(process.env.TON618_SERVER_BIN.trim());
    }
    if (process.resourcesPath) {
      candidates.push(join(process.resourcesPath, "bin", binName));
    }
    // Dev monorepo build: apps/desktop/out/main -> ../../../../server/bin/ton618-server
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

  /**
   * Ensure a ton618-server backend is reachable. If the configured endpoint is
   * already healthy, attaches passively; otherwise spawns a local binary when
   * targeting localhost and a compiled binary exists.
   */
  async ensureStarted(): Promise<ServerStatus> {
    if (await this.checkHealth()) {
      this.running = true;
      this.lastError = undefined;
      return this.snapshot();
    }

    if (!isLocalApiUrl(this.apiBaseUrl)) {
      this.running = false;
      this.managed = false;
      this.lastError = `Remote server at ${this.apiBaseUrl} is not reachable`;
      return this.snapshot();
    }

    if (this.child && !this.child.killed && this.child.exitCode === null) {
      return this.waitForHealth();
    }

    const binaryPath = this.findServerBinary();
    if (!binaryPath) {
      this.running = false;
      this.managed = false;
      this.lastError =
        "No running ton618-server detected and local server binary was not found";
      return this.snapshot();
    }

    const env: NodeJS.ProcessEnv = { ...process.env };
    const addr = deriveListenAddr(this.apiBaseUrl);
    if (addr && !env.TON618_ADDR) {
      env.TON618_ADDR = addr;
    }
    if (!env.DATABASE_URL?.trim()) {
      env.DATABASE_URL = LOCAL_DATABASE_URL;
    }

    this.stopping = false;
    this.lastError = undefined;

    try {
      const child = spawn(binaryPath, [], {
        env,
        stdio: ["ignore", "pipe", "pipe"],
        windowsHide: true,
      });

      this.child = child;
      this.managed = true;

      child.stderr?.setEncoding("utf8");
      child.stderr?.on("data", (chunk: string) => {
        const lines = chunk
          .split(/\r?\n/)
          .map((line) => line.trim())
          .filter(Boolean);
        const last = lines[lines.length - 1];
        if (last && !this.running) {
          this.lastError = last;
        }
      });

      child.on("error", (err) => {
        this.running = false;
        this.lastError = err.message;
      });

      child.on("exit", (code, signal) => {
        if (this.child === child) {
          this.child = null;
        }
        this.running = false;
        if (!this.stopping) {
          this.lastError =
            code != null
              ? `ton618-server exited with code ${code}`
              : signal
                ? `ton618-server terminated by ${signal}`
                : "ton618-server stopped";
        }
      });

      return await this.waitForHealth();
    } catch (err) {
      this.child = null;
      this.managed = false;
      this.running = false;
      this.lastError = err instanceof Error ? err.message : String(err);
      return this.snapshot();
    }
  }

  private async waitForHealth(): Promise<ServerStatus> {
    const deadline = Date.now() + STARTUP_WAIT_MS;
    while (Date.now() < deadline) {
      if (!this.child || this.child.exitCode !== null) {
        this.running = false;
        return this.snapshot();
      }
      if (await this.checkHealth(600)) {
        this.running = true;
        this.lastError = undefined;
        return this.snapshot();
      }
      await delay(STARTUP_POLL_MS);
    }
    this.running = await this.checkHealth(800);
    if (!this.running && !this.lastError) {
      this.lastError = `Timed out waiting for ton618-server at ${this.apiBaseUrl}`;
    }
    return this.snapshot();
  }

  async getStatus(): Promise<ServerStatus> {
    const healthy = await this.checkHealth();
    this.running = healthy;
    if (healthy) {
      this.lastError = undefined;
    }
    return this.snapshot();
  }

  async restart(): Promise<void> {
    await this.stop();
    await this.ensureStarted();
  }

  async stop(): Promise<void> {
    const child = this.child;
    if (!child) {
      this.managed = false;
      return;
    }

    this.stopping = true;
    this.child = null;
    this.managed = false;
    this.running = false;

    if (child.exitCode !== null || child.killed) {
      return;
    }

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

  private snapshot(): ServerStatus {
    return {
      running: this.running,
      url: this.apiBaseUrl,
      managed: this.managed,
      ...(this.child?.pid ? { pid: this.child.pid } : {}),
      ...(this.lastError ? { error: this.lastError } : {}),
    };
  }
}
