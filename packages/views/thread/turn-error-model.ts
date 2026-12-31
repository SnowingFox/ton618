import { formatWaitingUntil, type TurnErrorKind } from "@ton618/core";
import type { ErrorCardTone, NoticeDetail } from "@ton618/ui";
import { machineFailureCopy } from "../machines/machine-model";
import { routeErrorCopy } from "./route-error-copy";
import { isMoneyStop, moneyStopCopy, type MoneyStopFacts } from "./money-stop-copy";
import { formatModelDisplayName } from "./thread-metrics";

/** A server update (restart, crash, drain cap) ended the turn, not the user (TON-145). */
export const SERVER_RESTARTED_CODE = "server_restarted";
export const SERVER_RESTARTED_LABEL = "Interrupted by a server update";

const LLM_GATEWAY_ERROR_CODES = new Set([
  "user_gateway_error",
  "gateway_connection_error",
  "gateway_auth_error",
  "gateway_error",
  "provider_error",
  "llm_error",
  "upstream_error",
  "upstream_unavailable",
  "route_unavailable",
  "auth_unavailable",
]);

const NON_GATEWAY_EXCLUDED_CODES = new Set([
  "bypass_permissions_disabled",
  "out_of_credits",
  "model_out_of_credits",
  "insufficient_credits",
  "no_plan",
  "plan_size_locked",
  "context_length_exceeded",
  "prompt_too_long",
  "content_policy_violation",
  "model_not_found",
  "error_max_turns",
  "error_max_budget_usd",
  "error_max_structured_output_retries",
  "server_restarted",
  "start_turn_failed",
  // Classified route failures have their own words (route-error-copy.ts).
  "subscription_not_connected",
  "official_unavailable",
  "missing_api_key",
  "upstream_auth_failed",
  "personal_route_not_yours",
  "route_mismatch",
  "magpie_unavailable",
  "device_offline",
  "cloud_no_route",
  "cloud_subscription",
  "free_models_used_up",
  "free_models_too_little",
  "run_limit_reached",
  "member_cap",
  "organization_cap",
]);

/**
 * Matches Ton618 internal managed-gateway auth / relay strings that may exist in
 * older persisted turns before server-side sanitization was introduced.
 */
const INTERNAL_GATEWAY_LEAK_RE =
  /invalid or unknown token|route gateways accept turn tokens only|this turn token is for another route|this token cannot use the official gateway|could not verify the token|\/gateway\/official/i;

const USER_GATEWAY_PREFIX_RE =
  /^Your (?:custom )?gateway(?:\s*\([^)]+\))?:|^Your (?:[^:\n]+\s+)?subscription:/i;

const GENERIC_ERROR_TITLES: Record<string, string> = {
  "": "Turn failed",
  success: "Turn failed",
  error: "Turn failed",
  unknown: "Turn failed",
  turn_failed: "Turn failed",
  error_during_execution: "Turn failed",
  claude_error: "Turn failed",
  codex_error: "Turn failed",
  codex_turn_failed: "Turn failed",
  codex_exec_error: "Turn failed",
  codex_exec_failed: "Turn failed",
  opencode_error: "Turn failed",
  opencode_run_error: "Turn failed",
  opencode_acp_error: "Turn failed",
  wait_error: "Turn failed",
  start_turn_failed: "Couldn't start turn",
  process_exit_error: "Agent process exited unexpectedly",
  process_exited_unexpectedly: "Agent process exited unexpectedly",
  stream_read_error: "Lost connection to agent",
  server_restarted: "Interrupted by a server update",
  context_length_exceeded: "Context limit reached",
  prompt_too_long: "Context limit reached",
  content_policy_violation: "Response blocked by policy",
  model_not_found: "Model unavailable",
  rate_limited: "Rate limit reached",
  error_max_turns: "Turn limit reached",
  error_max_budget_usd: "Budget limit reached",
  error_max_structured_output_retries: "Structured output limit reached",
  timeout: "Request timed out",
  gateway_connection_error: "Gateway connection issue",
  user_gateway_error: "Error from your gateway",
  gateway_auth_error: "Authentication failed",
  provider_error: "Model request failed",
  llm_error: "Model request failed",
  out_of_credits: "Credits used up",
  model_out_of_credits: "Official models need credits",
  insufficient_credits: "Credits used up",
  subscription_not_connected: "Subscription not connected",
  official_unavailable: "Official models unavailable",
  missing_api_key: "API key missing",
  upstream_auth_failed: "Sign-in rejected",
  personal_route_not_yours: "Pick your own model",
  route_mismatch: "Model not available here",
  magpie_unavailable: "Magpie isn't reachable",
  device_offline: "Device went offline",
  cloud_no_route: "Pick a model for this thread",
  cloud_subscription: "Subscription sign-ins aren't supported in Cloud",
  free_models_used_up: "Free models are used up for this month",
  free_models_too_little: "This call costs more than what is left this month",
  run_limit_reached: "Cloud run limit reached",
  member_cap: "Spending cap reached",
  organization_cap: "Spending cap reached",
};

/**
 * Reports whether an error block or failed turn represents an LLM / gateway error
 * (either Ton618's managed gateway or the user's own gateway / Magpie / subscription /
 * BYOK provider).
 */
export function isLlmGatewayError(code?: string, message?: string): boolean {
  const normalized = code?.trim().toLowerCase() ?? "";
  if (normalized.startsWith("machine_") || NON_GATEWAY_EXCLUDED_CODES.has(normalized)) {
    return false;
  }
  if (LLM_GATEWAY_ERROR_CODES.has(normalized)) {
    return true;
  }
  const raw = message?.trim() ?? "";
  if (!raw) {
    return false;
  }
  return INTERNAL_GATEWAY_LEAK_RE.test(raw) || USER_GATEWAY_PREFIX_RE.test(raw);
}

/**
 * Formats a generic error code into a clean human-readable title. Never returns
 * `"success"` and turns raw `snake_case` harness codes like `error_during_execution`
 * into calm copy like `"Turn failed"`.
 */
export function formatGenericErrorTitle(code?: string): string {
  const normalized = code?.trim().toLowerCase() ?? "";
  const mapped = GENERIC_ERROR_TITLES[normalized];
  if (mapped) {
    return mapped;
  }
  const words = normalized.replace(/[_-]+/g, " ").replace(/\s+/g, " ").trim();
  if (!words || words === "success") {
    return "Turn failed";
  }
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export type ParsedLlmGatewayError =
  | {
      kind: "managed_gateway";
      title: string;
      body: string;
    }
  | {
      kind: "user_gateway";
      title: string;
      badge: string;
      gatewayLabel?: string;
      detail: string;
    };

function formatUserGatewayTitle(label: string): string {
  const clean = label.trim();
  if (!clean) {
    return "Error from your gateway";
  }
  if (/subscription$/i.test(clean) || /gateway$/i.test(clean)) {
    return `Error from your ${clean}`;
  }
  return `Error from your ${clean} gateway`;
}

/**
 * Classifies an LLM / gateway error into either a sanitized managed-gateway notice
 * or a user-gateway passthrough notice with parsed gateway title and full raw detail.
 */
export function parseLlmGatewayError(
  code?: string,
  message?: string,
  gatewayLabel?: string,
): ParsedLlmGatewayError | undefined {
  if (!isLlmGatewayError(code, message)) {
    return undefined;
  }

  const normalized = code?.trim().toLowerCase() ?? "";
  const raw = (message ?? "").trim();

  if (
    normalized === "gateway_connection_error" ||
    (normalized !== "user_gateway_error" && INTERNAL_GATEWAY_LEAK_RE.test(raw))
  ) {
    return {
      kind: "managed_gateway",
      title: "Gateway connection issue",
      body: "There was a problem connecting to the AI gateway. Please try again in a moment.",
    };
  }

  let parsedLabel: string | undefined;
  let title = "Error from your gateway";
  let detail = raw;

  const namedGatewayMatch = raw.match(/^Your (?:custom )?gateway \(([^)]+)\):\s*([\s\S]*)$/i);
  const customGatewayMatch = !namedGatewayMatch
    ? raw.match(/^Your custom gateway:\s*([\s\S]*)$/i)
    : null;
  const namedSubMatch = !namedGatewayMatch && !customGatewayMatch
    ? raw.match(/^Your ([^:\n]+?)\s+subscription:\s*([\s\S]*)$/i)
    : null;
  const plainSubMatch = !namedGatewayMatch && !customGatewayMatch && !namedSubMatch
    ? raw.match(/^Your subscription:\s*([\s\S]*)$/i)
    : null;
  const plainGatewayMatch =
    !namedGatewayMatch && !customGatewayMatch && !namedSubMatch && !plainSubMatch
      ? raw.match(/^Your gateway:\s*([\s\S]*)$/i)
      : null;

  if (namedGatewayMatch) {
    parsedLabel = namedGatewayMatch[1]?.trim();
    title = formatUserGatewayTitle(parsedLabel ?? "");
    detail = namedGatewayMatch[2]?.trim() || raw;
  } else if (customGatewayMatch) {
    parsedLabel = "custom gateway";
    title = "Error from your custom gateway";
    detail = customGatewayMatch[1]?.trim() || raw;
  } else if (namedSubMatch) {
    const subName = namedSubMatch[1]?.trim() ?? "";
    parsedLabel = `${subName} subscription`;
    title = `Error from your ${subName} subscription`;
    detail = namedSubMatch[2]?.trim() || raw;
  } else if (plainSubMatch) {
    parsedLabel = "subscription";
    title = "Error from your subscription";
    detail = plainSubMatch[1]?.trim() || raw;
  } else if (plainGatewayMatch) {
    title = "Error from your gateway";
    detail = plainGatewayMatch[1]?.trim() || raw;
  } else if (gatewayLabel?.trim()) {
    parsedLabel = gatewayLabel.trim();
    title = formatUserGatewayTitle(parsedLabel);
  }

  return {
    kind: "user_gateway",
    title,
    badge: "Your gateway",
    gatewayLabel: parsedLabel,
    detail,
  };
}

/** What the person can do from the card. Retry is apart: it depends on the turn. */
export interface TurnErrorFix {
  label: string;
  href?: string;
  pickModel?: boolean;
  compact?: boolean;
  addCredits?: "llm" | "machine";
}

export interface TurnErrorCopy {
  tone: ErrorCardTone;
  title: string;
  text?: string;
  /** The text is the provider's own and may be long: two lines, and all of it in the details. */
  clamp?: boolean;
  details: NoticeDetail[];
  /** In order: the main one first. */
  fixes: TurnErrorFix[];
  /**
   * Whether Retry comes before the fixes, after them, or only once another model is picked. `continue`: a message goes on
   * with the turn instead, because Retry would drop what the agent did.
   */
  retry: "main" | "quiet" | "otherModel" | "continue";
}

export interface TurnErrorFacts extends Pick<MoneyStopFacts, "raisedBy" | "requestId" | "canManage"> {
  code?: string;
  message?: string;
  /** From the server. Missing on a turn whose error block an older server sent, or that has none. */
  kind?: TurnErrorKind;
  resetsAt?: string;
  modelKey?: string;
  /** Compacting works here. */
  canCompact?: boolean;
  now?: number;
}

const OTHER_MODEL: TurnErrorFix = { label: "Use a different model", pickModel: true };
const MODEL_SETTINGS: TurnErrorFix = { label: "Open model settings", href: "/settings/models" };
/** A message of the agent up to this long stands in the card as it is. */
const SHORT_MESSAGE = 160;

/** The one place that turns a failed turn into words and actions (TON-618). Cloud has its own (cloud-problem.ts). */
export function turnErrorCopy(facts: TurnErrorFacts): TurnErrorCopy {
  const { code, modelKey } = facts;
  const message = facts.message?.trim() ?? "";
  const model: NoticeDetail[] = modelKey?.trim() ? [{ label: "Model", value: formatModelDisplayName(modelKey) }] : [];

  if (code && isMoneyStop(code)) return moneyStopCopy({ ...facts, code, message });
  const route = routeErrorCopy(code, message);
  if (route) {
    const { retry, ...fix } = route.action;
    return {
      tone: route.calm ? "neutral" : "error",
      title: route.title,
      text: route.hint,
      details: route.detail ? [...model, { label: "Message", value: route.detail }] : [],
      fixes: retry ? [] : [fix],
      retry: route.needsOtherModel ? "otherModel" : retry ? "main" : "quiet",
    };
  }
  const machine = machineFailureCopy(code);
  if (machine) {
    return {
      tone: "error",
      title: machine.title,
      text: machine.body,
      details: message && message !== machine.title ? [{ label: "Message", value: message }] : [],
      fixes: [{ label: machine.link.label, href: machine.link.to }],
      retry: "quiet",
    };
  }
  const gateway = parseLlmGatewayError(code, message);
  if (gateway?.kind === "managed_gateway") {
    // Nothing of what our own gateway said, also not from a turn that was stored with it.
    return { tone: "error", title: "The AI gateway can't be reached", text: "This is usually temporary.", details: [], fixes: [OTHER_MODEL], retry: "main" };
  }
  const said = gateway?.detail ?? message;
  const label = gateway?.gatewayLabel;
  const words = kindCopy(facts.kind, facts, said, label) ?? kindCopy(KIND_OF_CODE.get(code?.trim().toLowerCase() ?? ""), facts, said, label);
  if (words) {
    const from: NoticeDetail[] = label ? [{ label: "From", value: label }] : [];
    return { ...words, details: [...model, ...from, ...(said ? [{ label: "Message", value: said }] : [])] };
  }
  const short = said.length <= SHORT_MESSAGE && !said.includes("\n");
  return {
    tone: "error",
    title: gateway ? "The model call failed" : formatGenericErrorTitle(code),
    text: said || undefined,
    clamp: !short,
    details: short ? [] : [...model, { label: "Message", value: said }],
    fixes: gateway ? [OTHER_MODEL] : [],
    retry: "main",
  };
}

/** Codes of ours that say the kind by themselves, for a turn without one. */
const KIND_OF_CODE = new Map<string, TurnErrorKind>([
  ["context_length_exceeded", "context_too_long"],
  ["prompt_too_long", "context_too_long"],
  ["content_policy_violation", "declined"],
  ["model_not_found", "model_unavailable"],
  ["rate_limited", "rate_limit"],
]);

/** Undefined for `unknown`, and for a kind that a newer server sends and this page has no words for. */
function kindCopy(kind: TurnErrorKind | undefined, facts: TurnErrorFacts, said: string, label = ""): Omit<TurnErrorCopy, "details"> | undefined {
  const model = facts.modelKey?.trim() ? formatModelDisplayName(facts.modelKey) : "This model";
  // "Claude subscription" is a plan of the person. A gateway only passes on what some provider said.
  const plan = / subscription$/.test(label) ? label.replace(/ subscription$/, "") : "";
  switch (kind) {
    case "usage_limit":
    case "rate_limit": {
      const title = kind === "rate_limit" ? "Too many requests" : plan ? `${plan} usage limit reached` : "Usage limit reached";
      const at = Date.parse(facts.resetsAt ?? "");
      const now = facts.now ?? Date.now();
      if (at > now) {
        // Before that time the same model says no again, so another one comes first.
        return { tone: "warning", title, text: `Resets ${resetTime(facts.resetsAt!, now)}.`, fixes: [OTHER_MODEL], retry: "quiet" };
      }
      const text = at ? "It has reset since then." : kind === "rate_limit" ? "Wait a moment, then try again." : "Use a different model, or try again later.";
      return { tone: "warning", title, text, fixes: [OTHER_MODEL], retry: "main" };
    }
    case "provider_credits":
      return { tone: "warning", title: plan ? `${plan} is out of credits` : "The provider account is out of credits", text: "Add some with the provider, or go on with a different model.", fixes: [OTHER_MODEL], retry: "quiet" };
    case "provider_unavailable":
      return { tone: "error", title: "The model provider is busy or can't be reached", text: "This is usually temporary.", fixes: [OTHER_MODEL], retry: "main" };
    case "model_access":
      return { tone: "warning", title: `No access to ${model}`, text: plan ? `Your ${plan} plan doesn't include it.` : "The account behind this sign-in or key can't use it.", fixes: [OTHER_MODEL, MODEL_SETTINGS], retry: "quiet" };
    case "access_denied":
      return { tone: "error", title: "The provider refused the request", text: said, clamp: true, fixes: [OTHER_MODEL, MODEL_SETTINGS], retry: "quiet" };
    case "model_unavailable":
      return { tone: "warning", title: `${model} isn't available`, text: "The provider doesn't offer this model here.", fixes: [OTHER_MODEL], retry: "quiet" };
    case "auth":
      return { tone: "error", title: label ? `${plan || label} rejected the sign-in or key` : "The sign-in or key was rejected", text: "Sign in again or update the key, then try again.", fixes: [MODEL_SETTINGS, OTHER_MODEL], retry: "quiet" };
    case "context_too_long":
      return facts.canCompact
        ? { tone: "warning", title: "The conversation is too long for this model", text: "Compact it to make room, then send your message again.", fixes: [{ label: "Compact", compact: true }, OTHER_MODEL], retry: "otherModel" }
        : { tone: "warning", title: "The conversation is too long for this model", text: "Use a model that takes more, or start a new thread.", fixes: [OTHER_MODEL], retry: "otherModel" };
    case "declined":
      return { tone: "warning", title: "The provider declined this request", text: "Its rules on content stopped the answer. Say it differently, or use a different model.", fixes: [OTHER_MODEL], retry: "quiet" };
    case "unknown":
    case undefined:
      return undefined;
    default:
      kind satisfies never; // a kind of this version needs words above
      return undefined;
  }
}

/** "at 3:20 PM", "Tue 9:00 AM", "Jan 4, 9:00 AM" */
function resetTime(iso: string, now: number): string {
  const text = formatWaitingUntil(iso, new Date(now));
  return /^\d/.test(text) ? `at ${text}` : text;
}
