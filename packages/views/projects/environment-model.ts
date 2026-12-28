/**
 * Pure helpers for the project Dev environment editor: a form-friendly draft of an
 * `EnvironmentSpec`, conversion back for PUT, validation (limits: phase timeouts
 * 60..3600 s, startup timeouts 1..3600 s), env var parsing, and prebuild status copy.
 */
import type {
  EnvironmentRepo,
  EnvironmentSpec,
  NamedCommand,
  Prebuild,
  PrebuildStatus,
  StartupTask,
} from "@ton618/core";

export const INITIALIZE_TIMEOUT_DEFAULT = 900;
export const REFRESH_TIMEOUT_DEFAULT = 300;
export const STARTUP_TIMEOUT_DEFAULT = 300;

export interface RepoDraft {
  url: string;
  branch: string;
  path: string;
  initialize: string;
  refresh: string;
  initializeTimeout: string;
  refreshTimeout: string;
  lazy: boolean;
  prebuild: boolean;
  /** Its scripts and timeouts come from the repository's setup file. They are sent back as they are. */
  fromFile?: Pick<EnvironmentRepo, "scripts" | "timeouts">;
}

export interface TaskDraft {
  name: string;
  command: string;
  cwd: string;
  port: string;
  timeout: string;
  /** The entry of a repository's setup file, sent back as it is. */
  fromFile?: StartupTask;
}

export interface CommandDraft {
  name: string;
  command: string;
  cwd: string;
  port: string;
  /** The entry of a repository's setup file, sent back as it is. */
  fromFile?: NamedCommand;
}

export interface EnvironmentDraft {
  size: string;
  image: string;
  repositories: RepoDraft[];
  startup: TaskDraft[];
  commands: CommandDraft[];
  /** KEY=value per line. */
  env: string;
  prebuildEnabled: boolean;
  prebuildSmallerSizes: boolean;
}

const str = (n: number | undefined): string => (n === undefined ? "" : String(n));

export function emptyRepoDraft(): RepoDraft {
  return {
    url: "",
    branch: "",
    path: "",
    initialize: "",
    refresh: "",
    initializeTimeout: "",
    refreshTimeout: "",
    lazy: false,
    prebuild: true,
  };
}

export function emptyTaskDraft(): TaskDraft {
  return { name: "", command: "", cwd: "", port: "", timeout: "" };
}

export function emptyCommandDraft(): CommandDraft {
  return { name: "", command: "", cwd: "", port: "" };
}

export function formatEnvVars(env: Record<string, string> | undefined): string {
  return Object.entries(env ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join("\n");
}

export interface ParsedEnv {
  env: Record<string, string>;
  errors: string[];
}

const ENV_KEY = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** `KEY=value` lines; blank lines and `#` comments are skipped; `export ` is tolerated. */
export function parseEnvVars(text: string): ParsedEnv {
  const env: Record<string, string> = {};
  const errors: string[] = [];
  text.split(/\r?\n/).forEach((raw, index) => {
    const line = raw.trim();
    if (!line || line.startsWith("#")) return;
    const body = line.startsWith("export ") ? line.slice(7).trim() : line;
    const eq = body.indexOf("=");
    if (eq <= 0) {
      errors.push(`Line ${index + 1}: expected KEY=value`);
      return;
    }
    const key = body.slice(0, eq).trim();
    let value = body.slice(eq + 1).trim();
    if (!ENV_KEY.test(key)) {
      errors.push(`Line ${index + 1}: "${key}" isn't a valid variable name`);
      return;
    }
    if (
      value.length >= 2 &&
      ((value.startsWith('"') && value.endsWith('"')) ||
        (value.startsWith("'") && value.endsWith("'")))
    ) {
      value = value.slice(1, -1);
    }
    env[key] = value;
  });
  return { env, errors };
}

export function specToDraft(spec: EnvironmentSpec): EnvironmentDraft {
  return {
    size: spec.size ?? "",
    image: spec.image ?? "",
    repositories: (spec.repositories ?? []).map((r) => ({
      url: r.url,
      branch: r.branch ?? "",
      path: r.path ?? "",
      initialize: r.scripts?.initialize ?? "",
      refresh: r.scripts?.refresh ?? "",
      initializeTimeout: str(r.timeouts?.initialize),
      refreshTimeout: str(r.timeouts?.refresh),
      lazy: Boolean(r.lazy),
      prebuild: r.prebuild ?? true,
      ...(r.source === "repo" ? { fromFile: { scripts: r.scripts, timeouts: r.timeouts } } : {}),
    })),
    startup: (spec.startup ?? []).map((t) => ({
      name: t.name,
      command: t.command,
      cwd: t.cwd ?? "",
      port: str(t.port),
      timeout: str(t.timeout),
      ...(t.repo ? { fromFile: t } : {}),
    })),
    commands: (spec.commands ?? []).map((c) => ({
      name: c.name,
      command: c.command,
      cwd: c.cwd ?? "",
      port: str(c.port),
      ...(c.repo ? { fromFile: c } : {}),
    })),
    env: formatEnvVars(spec.env),
    prebuildEnabled: Boolean(spec.prebuild?.enabled),
    prebuildSmallerSizes: Boolean(spec.prebuild?.smallerSizes),
  };
}

function toInt(value: string): number | undefined {
  const trimmed = value.trim();
  if (!trimmed) return undefined;
  const n = Number(trimmed);
  return Number.isInteger(n) ? n : Number.NaN;
}

function opt(value: string): string | undefined {
  const trimmed = value.trim();
  return trimmed ? trimmed : undefined;
}

export interface DraftValidation {
  /** Field path ("repositories.0.url", "startup.1.port", "env") → message. */
  errors: Record<string, string>;
  valid: boolean;
}

function checkRange(
  errors: Record<string, string>,
  key: string,
  raw: string,
  min: number,
  max: number,
  what: string,
): void {
  const n = toInt(raw);
  if (n === undefined) return;
  if (Number.isNaN(n) || n < min || n > max) {
    errors[key] = `${what} must be a whole number from ${min} to ${max}`;
  }
}

export function validateDraft(draft: EnvironmentDraft): DraftValidation {
  const errors: Record<string, string> = {};
  draft.repositories.forEach((r, i) => {
    if (!r.url.trim()) errors[`repositories.${i}.url`] = "Repository URL is required";
    checkRange(errors, `repositories.${i}.initializeTimeout`, r.initializeTimeout, 60, 3600, "Timeout");
    checkRange(errors, `repositories.${i}.refreshTimeout`, r.refreshTimeout, 60, 3600, "Timeout");
  });
  const taskNames = new Set<string>();
  draft.startup.forEach((t, i) => {
    if (!t.name.trim()) errors[`startup.${i}.name`] = "Name is required";
    else if (taskNames.has(t.name.trim())) errors[`startup.${i}.name`] = "Names must be unique";
    taskNames.add(t.name.trim());
    if (!t.command.trim()) errors[`startup.${i}.command`] = "Command is required";
    checkRange(errors, `startup.${i}.port`, t.port, 1, 65535, "Port");
    checkRange(errors, `startup.${i}.timeout`, t.timeout, 1, 3600, "Timeout");
  });
  const commandNames = new Set<string>();
  draft.commands.forEach((c, i) => {
    if (!c.name.trim()) errors[`commands.${i}.name`] = "Name is required";
    else if (commandNames.has(c.name.trim())) errors[`commands.${i}.name`] = "Names must be unique";
    commandNames.add(c.name.trim());
    if (!c.command.trim()) errors[`commands.${i}.command`] = "Command is required";
    checkRange(errors, `commands.${i}.port`, c.port, 1, 65535, "Port");
  });
  const parsed = parseEnvVars(draft.env);
  if (parsed.errors.length > 0) errors.env = parsed.errors[0]!;
  return { errors, valid: Object.keys(errors).length === 0 };
}

/** Draft → spec for `PUT /projects/{id}/environment`. Call `validateDraft` first. */
export function draftToSpec(
  draft: EnvironmentDraft,
  base?: Pick<EnvironmentSpec, "format_version">,
): EnvironmentSpec {
  const repositories: EnvironmentRepo[] = draft.repositories.map((r) => {
    const initialize = opt(r.initialize);
    const refresh = opt(r.refresh);
    const initTimeout = toInt(r.initializeTimeout);
    const refreshTimeout = toInt(r.refreshTimeout);
    return {
      url: r.url.trim(),
      ...(opt(r.branch) ? { branch: opt(r.branch) } : {}),
      ...(opt(r.path) ? { path: opt(r.path) } : {}),
      ...(r.fromFile ? { ...(r.fromFile.scripts ? { scripts: r.fromFile.scripts } : {}), ...(r.fromFile.timeouts ? { timeouts: r.fromFile.timeouts } : {}) } : {}),
      ...(!r.fromFile && (initialize || refresh)
        ? { scripts: { ...(initialize ? { initialize } : {}), ...(refresh ? { refresh } : {}) } }
        : {}),
      ...(!r.fromFile && (initTimeout !== undefined || refreshTimeout !== undefined)
        ? {
            timeouts: {
              ...(initTimeout !== undefined ? { initialize: initTimeout } : {}),
              ...(refreshTimeout !== undefined ? { refresh: refreshTimeout } : {}),
            },
          }
        : {}),
      ...(r.lazy ? { lazy: true } : {}),
      prebuild: r.prebuild && !r.lazy,
    };
  });
  const startup: StartupTask[] = draft.startup.map((t) => t.fromFile ?? ({
    name: t.name.trim(),
    command: t.command.trim(),
    ...(opt(t.cwd) ? { cwd: opt(t.cwd) } : {}),
    ...(toInt(t.port) !== undefined ? { port: toInt(t.port) } : {}),
    ...(toInt(t.timeout) !== undefined ? { timeout: toInt(t.timeout) } : {}),
  }));
  const commands: NamedCommand[] = draft.commands.map((c) => c.fromFile ?? ({
    name: c.name.trim(),
    command: c.command.trim(),
    ...(opt(c.cwd) ? { cwd: opt(c.cwd) } : {}),
    ...(toInt(c.port) !== undefined ? { port: toInt(c.port) } : {}),
  }));
  const env = parseEnvVars(draft.env).env;
  return {
    format_version: base?.format_version ?? 1,
    ...(opt(draft.size) ? { size: opt(draft.size) } : {}),
    ...(opt(draft.image) ? { image: opt(draft.image) } : {}),
    repositories,
    ...(startup.length > 0 ? { startup } : {}),
    ...(commands.length > 0 ? { commands } : {}),
    ...(Object.keys(env).length > 0 ? { env } : {}),
    prebuild: {
      enabled: draft.prebuildEnabled,
      ...(draft.prebuildEnabled && draft.prebuildSmallerSizes ? { smallerSizes: true } : {}),
    },
  };
}

/** Stable comparison for the "unsaved changes" state. */
export function draftsEqual(a: EnvironmentDraft, b: EnvironmentDraft): boolean {
  return JSON.stringify(a) === JSON.stringify(b);
}

// ---------------------------------------------------------------------------
// Prebuilds
// ---------------------------------------------------------------------------

export const PREBUILD_STATUS_META: Record<
  PrebuildStatus,
  { label: string; dotClass: string; live: boolean }
> = {
  queued: { label: "Queued", dotClass: "bg-muted-foreground-3", live: true },
  building: { label: "Building", dotClass: "animate-pulse bg-muted-foreground-2", live: true },
  ready: { label: "Ready", dotClass: "bg-success", live: false },
  failed: { label: "Failed", dotClass: "bg-destructive", live: false },
  superseded: { label: "Superseded", dotClass: "bg-muted-foreground-3", live: false },
  test: { label: "Test build", dotClass: "bg-info", live: false },
};

export function prebuildStatusMeta(status: PrebuildStatus | string) {
  return (
    PREBUILD_STATUS_META[status as PrebuildStatus] ?? {
      label: status,
      dotClass: "bg-muted-foreground-3",
      live: false,
    }
  );
}

export const PREBUILD_TRIGGER_LABEL: Record<Prebuild["trigger"], string> = {
  manual: "Manual",
  hourly: "Hourly check",
  config: "Config change",
  enable: "Snapshots enabled",
};

/** Elapsed build time: the recorded duration, or live time since start while building. */
export function prebuildElapsedMs(prebuild: Prebuild, nowMs: number): number | undefined {
  if (prebuild.durationMs > 0) return prebuild.durationMs;
  const started = prebuild.startedAt ? Date.parse(prebuild.startedAt) : Number.NaN;
  if (Number.isNaN(started)) return undefined;
  const end = prebuild.completedAt ? Date.parse(prebuild.completedAt) : nowMs;
  return Math.max(0, (Number.isNaN(end) ? nowMs : end) - started);
}
