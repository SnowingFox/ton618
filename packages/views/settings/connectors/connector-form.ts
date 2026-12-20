import type {
  Connector,
  ConnectorKind,
  ConnectorScope,
  CreateConnectorInput,
  LarkDomain,
  UpdateConnectorInput,
} from "@ton618/core";
import { effectiveLarkAccess, larkAccessSummary } from "./lark-integration-model";

/** Editable fields of the connector dialog (lists are newline/comma separated text). */
export interface ConnectorDraft {
  kind: ConnectorKind;
  scope?: ConnectorScope;
  name: string;
  botId: string;
  enabled: boolean;
  larkAppId: string;
  /** Empty while editing means "keep the stored secret". */
  larkAppSecret: string;
  larkDomain: LarkDomain;
  githubRepos: string;
  githubTriggerWord: string;
  githubAllowedLogins: string;
}

export const DEFAULT_GITHUB_TRIGGER = "@ton618";

export function emptyDraft(kind: ConnectorKind, botId = "", ghLogin = "", scope?: ConnectorScope): ConnectorDraft {
  return {
    kind,
    scope,
    name: "",
    botId,
    enabled: true,
    larkAppId: "",
    larkAppSecret: "",
    larkDomain: "feishu",
    githubRepos: "",
    githubTriggerWord: DEFAULT_GITHUB_TRIGGER,
    githubAllowedLogins: ghLogin,
  };
}

export function draftFromConnector(c: Connector): ConnectorDraft {
  return {
    kind: c.kind,
    scope: c.scope,
    name: c.name,
    botId: c.botId,
    enabled: c.enabled,
    larkAppId: c.lark?.appId ?? "",
    larkAppSecret: "",
    larkDomain: c.lark?.domain === "lark" ? "lark" : "feishu",
    githubRepos: (c.github?.repos ?? []).join("\n"),
    githubTriggerWord: c.github?.triggerWord || DEFAULT_GITHUB_TRIGGER,
    githubAllowedLogins: (c.github?.allowedLogins ?? []).join("\n"),
  };
}

/** Split a textarea/comma list into trimmed, de-duplicated entries. */
export function parseList(text: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const raw of text.split(/[\n,]+/)) {
    const v = raw.trim();
    if (!v || seen.has(v.toLowerCase())) continue;
    seen.add(v.toLowerCase());
    out.push(v);
  }
  return out;
}

/** `owner/repo`, `github.com/owner/repo` or a GitHub URL -> `owner/repo` (undefined when invalid). */
export function normalizeRepo(raw: string): string | undefined {
  let s = raw.trim().replace(/\.git$/, "").replace(/\/+$/, "");
  s = s.replace(/^(https?:\/\/)?github\.com\//i, "").replace(/^git@github\.com:/i, "");
  const parts = s.split("/");
  if (parts.length > 2) s = `${parts[0]}/${parts[1]}`;
  return /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/.test(s) ? s : undefined;
}

/** Validation message for the draft, or undefined when it can be saved. */
export function validateDraft(draft: ConnectorDraft, editing: boolean): string | undefined {
  if (draft.scope !== "workstreams" && !draft.botId) return "Pick the bot that answers these conversations.";
  if (draft.kind === "lark") {
    if (!draft.larkAppId.trim()) return "App ID is required.";
    if (!editing && !draft.larkAppSecret.trim()) return "App Secret is required.";
    return undefined;
  }
  const repos = parseList(draft.githubRepos);
  if (repos.length === 0) return "Add at least one repository (owner/repo).";
  const bad = repos.find((r) => !normalizeRepo(r));
  if (bad) return `"${bad}" is not a repository (use owner/repo).`;
  return undefined;
}

export function draftToCreateInput(draft: ConnectorDraft): CreateConnectorInput {
  const base = {
    kind: draft.kind,
    ...(draft.scope ? { scope: draft.scope } : {}),
    name: draft.name.trim() || undefined,
    ...(draft.scope === "workstreams" ? {} : { botId: draft.botId }),
    enabled: draft.enabled,
  };
  if (draft.kind === "lark") {
    return {
      ...base,
      lark: {
        appId: draft.larkAppId.trim(),
        appSecret: draft.larkAppSecret.trim(),
        domain: draft.larkDomain,
      },
    };
  }
  return {
    ...base,
    github: {
      repos: parseList(draft.githubRepos).map((r) => normalizeRepo(r) ?? r),
      triggerWord: draft.githubTriggerWord.trim() || DEFAULT_GITHUB_TRIGGER,
      allowedLogins: parseList(draft.githubAllowedLogins).map((l) => l.replace(/^@/, "")),
    },
  };
}

/** PATCH body for an edited connector; a blank secret keeps the stored one. */
export function draftToUpdateInput(draft: ConnectorDraft): UpdateConnectorInput {
  const create = draftToCreateInput(draft);
  const patch: UpdateConnectorInput = {
    name: draft.name.trim(),
    ...(draft.scope === "workstreams" ? {} : { botId: create.botId }),
    enabled: create.enabled,
  };
  if (create.lark) {
    patch.lark = { ...create.lark };
    if (!draft.larkAppSecret.trim()) delete patch.lark.appSecret;
  }
  if (create.github) patch.github = create.github;
  return patch;
}

export type ConnectorTone = "ok" | "off" | "error" | "busy";

/** Status dot tone and label for a connector row. */
export function connectorStatusView(c: Connector): { tone: ConnectorTone; label: string } {
  if (!c.enabled) return { tone: "off", label: "Disabled" };
  switch (c.status) {
    case "running":
      return { tone: "ok", label: c.kind === "github" ? "Polling" : "Connected" };
    case "starting":
      return { tone: "busy", label: "Connecting" };
    case "error":
      return { tone: "error", label: "Error" };
    default:
      return { tone: "off", label: "Stopped" };
  }
}

/** One-line summary of what a connector listens to. */
export function connectorSummary(c: Connector): string {
  if (c.kind === "lark") {
    const domain = c.lark?.domain === "lark" ? "Lark" : "Feishu";
    return `${domain} app ${c.lark?.appId || "?"} · ${larkAccessSummary(effectiveLarkAccess(c))}`;
  }
  const repos = c.github?.repos ?? [];
  return `${repos.join(", ") || "no repos"} · trigger ${c.github?.triggerWord || DEFAULT_GITHUB_TRIGGER}`;
}
