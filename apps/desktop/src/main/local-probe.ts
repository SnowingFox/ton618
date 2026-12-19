import { execFile } from "node:child_process";
import { readdirSync, readFileSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { delimiter, join } from "node:path";
import type {
  LocalAuthProbeResult,
  LocalDiscoveryResult,
  LocalMCPCandidate,
  LocalSkillCandidate,
} from "@galaxia/core";

const DEFAULT_MAGPIE_URL = "http://127.0.0.1:3425";
const MAGPIE_TIMEOUT_MS = 2_000;
const CLI_PROBE_TIMEOUT_MS = 3_000;
const MAX_SKILL_BYTES = 256 * 1024;

type CLIAuthLogin = LocalAuthProbeResult["claudeCode"]["login"];

function firstNonEmptyLine(primary: string, fallback = ""): string {
  for (const src of [primary, fallback]) {
    for (const line of src.split(/\r?\n/)) {
      const trimmed = line.trim();
      if (trimmed) return trimmed;
    }
  }
  return "";
}

export function buildAugmentedPath(
  currentPath = process.env.PATH ?? "",
  home = homedir(),
): string {
  const extras =
    process.platform === "win32"
      ? [join(home, ".local", "bin"), join(home, ".bun", "bin")]
      : [
          join(home, ".local", "bin"),
          "/opt/homebrew/bin",
          "/usr/local/bin",
          join(home, ".bun", "bin"),
        ];
  const existing = currentPath.split(delimiter).filter(Boolean);
  const seen = new Set(existing);
  const missing = extras.filter((dir) => !seen.has(dir));
  return [...existing, ...missing].join(delimiter);
}

/** Interprets `claude auth status --json` output (mirrors server/internal/target/target.go). */
export function parseClaudeAuthStatus(
  stdout: string,
  stderr = "",
): { login: CLIAuthLogin; plan: string | null } {
  const trimmed = stdout.trim() || stderr.trim();
  if (!trimmed) {
    return { login: "unknown", plan: null };
  }

  try {
    const payload = JSON.parse(trimmed) as {
      loggedIn?: unknown;
      authMethod?: unknown;
      subscriptionType?: unknown;
    };
    if (payload && typeof payload === "object" && "loggedIn" in payload) {
      if (!payload.loggedIn) {
        return { login: "signed-out", plan: null };
      }
      const method =
        typeof payload.authMethod === "string"
          ? payload.authMethod.toLowerCase()
          : "";
      if (method.includes("api")) {
        return { login: "api-key", plan: "API Key" };
      }
      if (
        method.includes("oauth") ||
        method.includes("subscription") ||
        method === ""
      ) {
        const tier =
          typeof payload.subscriptionType === "string"
            ? payload.subscriptionType.trim()
            : "";
        return { login: "subscription", plan: tier || "Pro / Max" };
      }
      return {
        login: "subscription",
        plan:
          typeof payload.authMethod === "string" && payload.authMethod.trim()
            ? payload.authMethod.trim()
            : null,
      };
    }
  } catch {
    // Fall back to plain-text parsing below.
  }

  const lower = trimmed.toLowerCase();
  if (lower.includes("not logged") || lower.includes("signed out")) {
    return { login: "signed-out", plan: null };
  }
  if (lower.includes("logged in")) {
    return { login: "subscription", plan: firstNonEmptyLine(trimmed) || null };
  }
  return { login: "unknown", plan: firstNonEmptyLine(trimmed) || null };
}

/** Interprets `codex login status` output (mirrors server/internal/target/target.go). */
export function parseCodexLoginStatus(
  stdout: string,
  stderr = "",
): { login: CLIAuthLogin; plan: string | null } {
  const combined = `${stdout}\n${stderr}`.trim();
  const lower = combined.toLowerCase();
  if (
    lower.includes("not logged") ||
    lower.includes("logged out") ||
    lower.includes("signed out")
  ) {
    return { login: "signed-out", plan: null };
  }
  if (lower.includes("chatgpt")) {
    return { login: "subscription", plan: "ChatGPT" };
  }
  if (
    lower.includes("api key") ||
    lower.includes("api_key") ||
    lower.includes("openai_api_key")
  ) {
    return { login: "api-key", plan: "API Key" };
  }
  if (lower.includes("logged in")) {
    return {
      login: "subscription",
      plan: firstNonEmptyLine(stdout, stderr) || null,
    };
  }
  return { login: "unknown", plan: firstNonEmptyLine(stdout, stderr) || null };
}

interface ExecCLIResult {
  stdout: string;
  stderr: string;
  missing: boolean;
  timedOut: boolean;
}

function execCLI(
  binary: string,
  args: string[],
  timeoutMs: number,
  home: string,
): Promise<ExecCLIResult> {
  return new Promise((resolve) => {
    const env: NodeJS.ProcessEnv = {
      ...process.env,
      PATH: buildAugmentedPath(process.env.PATH ?? "", home),
    };
    execFile(
      binary,
      args,
      {
        timeout: timeoutMs,
        env,
        windowsHide: true,
        maxBuffer: 256 * 1024,
      },
      (err, stdout, stderr) => {
        const outStr = typeof stdout === "string" ? stdout : "";
        const errStr = typeof stderr === "string" ? stderr : "";
        if (err) {
          const code = (err as NodeJS.ErrnoException).code;
          if (code === "ENOENT") {
            resolve({
              stdout: outStr,
              stderr: errStr,
              missing: true,
              timedOut: false,
            });
            return;
          }
          if (err.killed || code === "ETIMEDOUT") {
            resolve({
              stdout: outStr,
              stderr: errStr,
              missing: false,
              timedOut: true,
            });
            return;
          }
        }
        resolve({
          stdout: outStr,
          stderr: errStr,
          missing: false,
          timedOut: false,
        });
      },
    );
  });
}

function normalizeLoopbackMagpieUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const withScheme =
    /^https?:\/\//i.test(trimmed) ? trimmed : `http://${trimmed}`;
  try {
    const parsed = new URL(withScheme);
    if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
      return null;
    }
    const host = parsed.hostname.replace(/^\[|\]$/g, "").toLowerCase();
    const isLoopback =
      host === "localhost" ||
      host === "::1" ||
      /^127\.\d+\.\d+\.\d+$/.test(host);
    if (!isLoopback) return null;
    const cleanPath =
      parsed.pathname === "/" ? "" : parsed.pathname.replace(/\/+$/, "");
    return `${parsed.origin}${cleanPath}`;
  } catch {
    return null;
  }
}

export function resolveMagpieCandidateUrls(home = homedir()): string[] {
  const candidates: string[] = [];
  const gwPath = join(home, ".config", "magpie", "gateway.json");
  try {
    const raw = readFileSync(gwPath, "utf8");
    const parsed = JSON.parse(raw) as { addr?: unknown };
    if (typeof parsed?.addr === "string") {
      const normalized = normalizeLoopbackMagpieUrl(parsed.addr);
      if (normalized) {
        candidates.push(normalized);
      }
    }
  } catch {
    // Missing or malformed gateway.json — fall back to default Magpie port.
  }
  if (!candidates.includes(DEFAULT_MAGPIE_URL)) {
    candidates.push(DEFAULT_MAGPIE_URL);
  }
  return candidates;
}

function countModelsInResponse(body: unknown): number {
  if (Array.isArray(body)) return body.length;
  if (body && typeof body === "object") {
    const obj = body as { data?: unknown; models?: unknown };
    if (Array.isArray(obj.data)) return obj.data.length;
    if (Array.isArray(obj.models)) return obj.models.length;
  }
  return 0;
}

async function probeMagpie(
  home: string,
  fetchImpl: typeof globalThis.fetch,
): Promise<LocalAuthProbeResult["magpie"]> {
  const candidates = resolveMagpieCandidateUrls(home);
  for (const baseUrl of candidates) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), MAGPIE_TIMEOUT_MS);
    try {
      const res = await fetchImpl(`${baseUrl}/v1/models`, {
        method: "GET",
        signal: controller.signal,
      });
      if (res.ok) {
        let modelCount: number | undefined;
        try {
          const data = (await res.json()) as unknown;
          modelCount = countModelsInResponse(data);
        } catch {
          modelCount = 0;
        }
        return {
          reachable: true,
          url: baseUrl,
          modelCount,
        };
      }
    } catch {
      // Try next candidate URL
    } finally {
      clearTimeout(timer);
    }
  }
  return { reachable: false };
}

async function probeClaudeCode(
  home: string,
): Promise<LocalAuthProbeResult["claudeCode"]> {
  const res = await execCLI(
    "claude",
    ["auth", "status", "--json"],
    CLI_PROBE_TIMEOUT_MS,
    home,
  );
  if (res.missing) {
    return { login: "missing", plan: null };
  }
  if (res.timedOut && !res.stdout.trim() && !res.stderr.trim()) {
    return { login: "unknown", plan: null };
  }
  return parseClaudeAuthStatus(res.stdout, res.stderr);
}

async function probeCodex(
  home: string,
): Promise<LocalAuthProbeResult["codex"]> {
  const res = await execCLI(
    "codex",
    ["login", "status"],
    CLI_PROBE_TIMEOUT_MS,
    home,
  );
  if (res.missing) {
    return { login: "missing", plan: null };
  }
  if (res.timedOut && !res.stdout.trim() && !res.stderr.trim()) {
    return { login: "unknown", plan: null };
  }
  return parseCodexLoginStatus(res.stdout, res.stderr);
}

export async function probeLocalAuth(options?: {
  home?: string;
  fetchImpl?: typeof globalThis.fetch;
}): Promise<LocalAuthProbeResult> {
  const home = options?.home ?? homedir();
  const fetchImpl = options?.fetchImpl ?? globalThis.fetch.bind(globalThis);

  const [magpie, claudeCode, codex] = await Promise.all([
    probeMagpie(home, fetchImpl),
    probeClaudeCode(home),
    probeCodex(home),
  ]);

  return {
    magpie,
    claudeCode,
    codex,
  };
}

/** Parses YAML frontmatter `name:` / `description:` from a SKILL.md document. */
export function parseSkillFrontmatter(
  fallbackName: string,
  content: string,
): { name: string; description: string } {
  let name = fallbackName;
  let description = "";
  const trimmed = content.trim();
  if (!trimmed.startsWith("---")) {
    return { name, description };
  }
  const rest = trimmed.slice(3);
  const end = rest.indexOf("\n---");
  if (end < 0) {
    return { name, description };
  }
  const frontmatter = rest.slice(0, end);
  for (const rawLine of frontmatter.split(/\r?\n/)) {
    const line = rawLine.trim();
    const colon = line.indexOf(":");
    if (colon <= 0) continue;
    const key = line.slice(0, colon).trim().toLowerCase();
    const val = line
      .slice(colon + 1)
      .trim()
      .replace(/^["']+|["']+$/g, "");
    if (key === "name" && val) {
      name = val;
    } else if (key === "description" && val && !description) {
      description = val;
    }
  }
  return { name, description };
}

function toStringArray(value: unknown): string[] | undefined {
  if (!Array.isArray(value)) return undefined;
  const items = value.filter((item): item is string => typeof item === "string");
  return items.length > 0 ? items : undefined;
}

function toStringRecord(value: unknown): Record<string, string> | undefined {
  if (!value || typeof value !== "object" || Array.isArray(value)) {
    return undefined;
  }
  const out: Record<string, string> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (typeof v === "string") {
      out[k] = v;
    }
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

/**
 * Scans local Claude Code, Codex, and Agents skill directories plus Claude MCP config
 * files on this computer (mirrors server/internal/api/handlers_skills.go).
 */
export function scanLocalSkillsAndMCP(
  home = homedir(),
): LocalDiscoveryResult {
  const skillRoots: Array<{
    source: "claude-code" | "codex" | "agents";
    dir: string;
  }> = [
    { source: "claude-code", dir: join(home, ".claude", "skills") },
    { source: "codex", dir: join(home, ".codex", "skills") },
    { source: "agents", dir: join(home, ".agents", "skills") },
  ];

  const byName = new Map<string, LocalSkillCandidate>();

  for (const root of skillRoots) {
    let entries: string[];
    try {
      entries = readdirSync(root.dir);
    } catch {
      continue;
    }

    for (const entryName of entries) {
      if (entryName.startsWith(".")) continue;
      const skillDir = join(root.dir, entryName);
      try {
        if (!statSync(skillDir).isDirectory()) continue;
      } catch {
        continue;
      }

      const skillFile = join(skillDir, "SKILL.md");
      let raw: Buffer;
      try {
        const fileStat = statSync(skillFile);
        if (!fileStat.isFile() || fileStat.size === 0 || fileStat.size > MAX_SKILL_BYTES) {
          continue;
        }
        raw = readFileSync(skillFile);
      } catch {
        continue;
      }

      if (raw.length === 0 || raw.length > MAX_SKILL_BYTES) {
        continue;
      }
      const content = raw.toString("utf8");
      const { name, description } = parseSkillFrontmatter(entryName, content);
      const key = name.toLowerCase();
      if (byName.has(key)) continue;

      byName.set(key, {
        name,
        ...(description ? { description } : {}),
        source: root.source,
        path: skillFile,
        content,
      });
    }
  }

  const skills = Array.from(byName.values()).sort((a, b) =>
    a.name.localeCompare(b.name),
  );

  const mcpServers: LocalMCPCandidate[] = [];
  const seenMcp = new Set<string>();
  const mcpConfigPaths = [
    join(home, ".claude.json"),
    join(home, ".claude", "settings.json"),
  ];

  for (const cfgPath of mcpConfigPaths) {
    let parsed: { mcpServers?: unknown };
    try {
      const raw = readFileSync(cfgPath, "utf8");
      parsed = JSON.parse(raw) as { mcpServers?: unknown };
    } catch {
      continue;
    }

    if (
      !parsed ||
      typeof parsed !== "object" ||
      !parsed.mcpServers ||
      typeof parsed.mcpServers !== "object" ||
      Array.isArray(parsed.mcpServers)
    ) {
      continue;
    }

    for (const [name, entry] of Object.entries(
      parsed.mcpServers as Record<string, unknown>,
    )) {
      const low = name.trim().toLowerCase();
      if (!low || seenMcp.has(low)) continue;
      if (!entry || typeof entry !== "object" || Array.isArray(entry)) continue;

      const srv = entry as {
        type?: unknown;
        command?: unknown;
        args?: unknown;
        url?: unknown;
        env?: unknown;
        headers?: unknown;
      };
      seenMcp.add(low);

      const url = typeof srv.url === "string" && srv.url.trim() ? srv.url.trim() : undefined;
      const command =
        typeof srv.command === "string" && srv.command.trim()
          ? srv.command.trim()
          : undefined;
      const explicitType =
        typeof srv.type === "string" && srv.type.trim() ? srv.type.trim() : "";
      const transport = explicitType || (url ? "http" : "stdio");
      const args = toStringArray(srv.args);
      const env = toStringRecord(srv.env);
      const headers = toStringRecord(srv.headers);

      mcpServers.push({
        name,
        source: "claude-code",
        transport,
        ...(command ? { command } : {}),
        ...(args ? { args } : {}),
        ...(url ? { url } : {}),
        ...(env ? { env } : {}),
        ...(headers ? { headers } : {}),
      });
    }
  }

  mcpServers.sort((a, b) => a.name.localeCompare(b.name));

  return {
    desktopRequired: false,
    skills,
    mcpServers,
  };
}
