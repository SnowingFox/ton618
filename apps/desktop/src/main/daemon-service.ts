import { execFile } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";

/**
 * TON-143: the desktop app keeps its computer online through the same per-user background
 * service the CLI installs (`ton618-daemon pair`): a LaunchAgent on macOS, a systemd user unit
 * on Linux, label `ai.ton618.daemon`, pairing in `~/.ton618/daemon.json`. So there is only ever
 * one daemon per computer, it survives the window closing, a crash, logout and reboot, and the
 * desktop adopts a service the CLI already installed.
 *
 * Everything goes through the daemon binary (`install`, `status --json`, `start`, `stop`,
 * `uninstall`); the node token is passed in the environment, never on the command line.
 */

export const SERVICE_LABEL_DEFAULT = "ai.ton618.daemon";

/** `ton618-daemon status --json`. */
export interface DaemonServiceReport {
  paired: boolean;
  server?: string;
  nodeId?: string;
  name?: string;
  managedBy?: string;
  configPath: string;
  service?: "launchd" | "systemd";
  unitPath?: string;
  serviceStatus: {
    installed: boolean;
    enabled: boolean;
    running: boolean;
    pid?: number;
    lastExit?: string;
  };
  daemon?: {
    pid: number;
    runsAs?: string;
    nodeId?: string;
    server?: string;
    version?: string;
    connected: boolean;
    lastError?: string;
    upgradePending?: boolean;
  };
  logPath?: string;
  problem?: string;
}

export type ExecFileLike = (
  file: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
) => Promise<{ code: number; stdout: string; stderr: string }>;

export const execFileAsync: ExecFileLike = (file, args, options) =>
  new Promise((resolve) => {
    execFile(
      file,
      args,
      { env: options.env, timeout: options.timeout, maxBuffer: 4 << 20, windowsHide: true },
      (err, stdout, stderr) => {
        const code =
          err && typeof (err as NodeJS.ErrnoException & { code?: unknown }).code === "number"
            ? ((err as unknown as { code: number }).code)
            : err
              ? 1
              : 0;
        resolve({ code, stdout: String(stdout), stderr: String(stderr) });
      },
    );
  });

/** Exit code of `ton618-daemon install` when this computer is paired with another server. */
export const EXIT_PAIRED_ELSEWHERE = 4;

export function serviceSupported(platform: NodeJS.Platform = process.platform): boolean {
  return platform === "darwin" || platform === "linux";
}

/** Whether two server URLs (http(s) or ws(s), with or without /ws/nodes) are the same server. */
export function sameServerUrl(a: string | undefined, b: string | undefined): boolean {
  const norm = (raw: string | undefined): string | null => {
    if (!raw) return null;
    try {
      const u = new URL(raw.trim());
      const secure = u.protocol === "https:" || u.protocol === "wss:";
      const port = u.port || (secure ? "443" : "80");
      const path = u.pathname.replace(/\/ws\/nodes\/?$/, "").replace(/\/+$/, "");
      return `${secure ? "s" : "p"}://${u.hostname.toLowerCase()}:${port}${path}`;
    } catch {
      return null;
    }
  };
  const na = norm(a);
  return na !== null && na === norm(b);
}

/** Turns a ws(s)://host/ws/nodes URL into the http(s) server base URL the daemon saves. */
export function httpServerUrl(wsUrl: string): string {
  return wsUrl
    .trim()
    .replace(/^ws:\/\//i, "http://")
    .replace(/^wss:\/\//i, "https://")
    .replace(/\/ws\/nodes\/?$/, "")
    .replace(/\/+$/, "");
}

export interface ServiceControllerOptions {
  findBinary: () => string | null;
  exec?: ExecFileLike;
  env?: NodeJS.ProcessEnv;
  label?: string;
}

export class DaemonServiceController {
  private readonly findBinary: () => string | null;
  private readonly exec: ExecFileLike;
  private readonly baseEnv: NodeJS.ProcessEnv;
  readonly label: string;

  constructor(options: ServiceControllerOptions) {
    this.findBinary = options.findBinary;
    this.exec = options.exec ?? execFileAsync;
    this.baseEnv = options.env ?? process.env;
    this.label =
      options.label?.trim() ||
      this.baseEnv.TON618_SERVICE_LABEL?.trim() ||
      SERVICE_LABEL_DEFAULT;
  }

  private env(extra: Record<string, string | undefined> = {}): NodeJS.ProcessEnv {
    const env: NodeJS.ProcessEnv = { ...this.baseEnv, TON618_SERVICE_LABEL: this.label };
    delete env.TON618_NODE_TOKEN;
    for (const [k, v] of Object.entries(extra)) {
      if (v === undefined) delete env[k];
      else env[k] = v;
    }
    return env;
  }

  private async run(
    args: string[],
    extra: Record<string, string | undefined> = {},
    timeout = 60_000,
  ): Promise<{ code: number; stdout: string; stderr: string }> {
    const bin = this.findBinary();
    if (!bin) {
      return { code: 127, stdout: "", stderr: "ton618-daemon binary not found" };
    }
    return this.exec(bin, args, { env: this.env(extra), timeout });
  }

  private serverArgs(serverUrl?: string): string[] {
    const trimmed = serverUrl?.trim();
    return trimmed ? ["--server", httpServerUrl(trimmed)] : [];
  }

  async status(serverUrl?: string): Promise<DaemonServiceReport | null> {
    const res = await this.run(["status", "--json", ...this.serverArgs(serverUrl)], {}, 15_000);
    return parseReport(res.stdout);
  }

  /**
   * Hand the desktop's node to the service: save the pairing and install/refresh the service.
   * Returns `pairedElsewhere` when the CLI paired this computer with another server (the
   * desktop then runs its own daemon only while it is open, and never touches that pairing).
   */
  async install(input: {
    serverUrl: string;
    nodeId: string;
    nodeToken: string;
    name: string;
  }): Promise<{ ok: boolean; report: DaemonServiceReport | null; pairedElsewhere?: boolean; error?: string }> {
    const res = await this.run(
      [
        "install",
        "--server",
        input.serverUrl,
        "--node-id",
        input.nodeId,
        "--name",
        input.name,
        "--managed-by",
        "desktop",
        "--wait",
        "20s",
      ],
      { TON618_NODE_TOKEN: input.nodeToken },
      90_000,
    );
    if (res.code === EXIT_PAIRED_ELSEWHERE) {
      return { ok: false, report: null, pairedElsewhere: true, error: lastLine(res.stderr) };
    }
    const report = parseReport(res.stdout);
    if (res.code !== 0) {
      return { ok: false, report, error: lastLine(res.stderr) || `ton618-daemon install exited ${res.code}` };
    }
    return { ok: true, report };
  }

  async start(serverUrl?: string): Promise<boolean> {
    return (await this.run(["start", "--wait", "0", ...this.serverArgs(serverUrl)])).code === 0;
  }

  async stop(serverUrl?: string): Promise<boolean> {
    return (await this.run(["stop", ...this.serverArgs(serverUrl)])).code === 0;
  }

  /** Remove the service and the saved pairing (sign-out of the desktop's own device). */
  async uninstall(serverUrl?: string): Promise<boolean> {
    return (await this.run(["uninstall", ...this.serverArgs(serverUrl)])).code === 0;
  }
}

function lastLine(text: string): string {
  const lines = text.trim().split(/\r?\n/).filter(Boolean);
  return (lines[lines.length - 1] ?? "").replace(/^ton618-daemon:\s*/, "");
}

export function parseReport(stdout: string): DaemonServiceReport | null {
  const start = stdout.indexOf("{");
  if (start < 0) return null;
  try {
    const parsed = JSON.parse(stdout.slice(start)) as DaemonServiceReport;
    return parsed && typeof parsed === "object" && "serviceStatus" in parsed ? parsed : null;
  } catch {
    return null;
  }
}

/** The pairing the CLI or a previous run saved, read without the binary (no token returned). */
export function readSavedPairing(
  env: NodeJS.ProcessEnv = process.env,
): { server: string; nodeId: string; managedBy?: string } | null {
  const configured = env.TON618_DAEMON_CONFIG?.trim();
  const path = configured
    ? configured.replace(/^~(?=$|\/)/, homedir())
    : join(homedir(), ".ton618", "daemon.json");
  if (!existsSync(path)) return null;
  try {
    const raw = JSON.parse(readFileSync(path, "utf8")) as Record<string, unknown>;
    const server = typeof raw.server === "string" ? raw.server : "";
    const nodeId = typeof raw.nodeId === "string" ? raw.nodeId : "";
    if (!server || !nodeId) return null;
    return {
      server,
      nodeId,
      ...(typeof raw.managedBy === "string" && raw.managedBy ? { managedBy: raw.managedBy } : {}),
    };
  } catch {
    return null;
  }
}
