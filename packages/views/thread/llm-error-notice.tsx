import * as React from "react";
import { AlertCircle, CloudOff } from "lucide-react";
import { ModelName } from "@ton618/ui";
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
  // Classified route failures render RouteErrorNotice (with a fix action).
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
 * handled by `LlmErrorNotice` (either Ton618's managed gateway or the user's own
 * gateway / Magpie / subscription / BYOK provider).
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

export interface LlmErrorNoticeProps {
  code?: string;
  message?: string;
  gatewayLabel?: string;
  /** The turn's model key; shown with its maker logo beside the title. */
  model?: string;
}

/**
 * Calm, route-aware error notice for LLM / gateway turn failures:
 * - Managed / official gateway (`gateway_connection_error`): calm connection notice with
 *   no internal tokens, URLs, or upstream HTTP details leaked.
 * - User's own gateway / Magpie / subscription (`user_gateway_error`): clear source heading,
 *   subtle "Your gateway" badge, and the full passthrough error message in a readable block.
 */
export function LlmErrorNotice({
  code,
  message,
  gatewayLabel,
  model,
}: LlmErrorNoticeProps): React.JSX.Element | null {
  const parsed = parseLlmGatewayError(code, message, gatewayLabel);
  if (!parsed) {
    return null;
  }

  if (parsed.kind === "managed_gateway") {
    return (
      <div
        data-slot="llm-error-notice"
        data-error-kind="managed_gateway"
        data-code={code}
        className="mx-[var(--ui-tool-call-card-outdent)] flex items-start gap-2.5 rounded-xl border border-border-1 bg-secondary/45 px-3.5 py-2.5 text-caption"
      >
        <CloudOff className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
            <span className="font-medium text-foreground">{parsed.title}</span>
            {model?.trim() && <ErrorModelChip model={model} />}
          </span>
          <span className="text-foreground/80">{parsed.body}</span>
        </div>
      </div>
    );
  }

  return (
    <div
      data-slot="llm-error-notice"
      data-error-kind="user_gateway"
      data-code={code}
      className="mx-[var(--ui-tool-call-card-outdent)] flex items-start gap-2.5 rounded-xl border border-border-1 bg-destructive-soft/30 px-3.5 py-2.5 text-caption"
    >
      <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="font-medium text-destructive">{parsed.title}</span>
          <span
            data-slot="llm-error-badge"
            className="inline-flex items-center rounded-md border border-border-1 bg-secondary/80 px-1.5 py-0.5 text-[10.5px] font-medium leading-none text-muted-foreground-1"
          >
            {parsed.badge}
          </span>
          {model?.trim() && <ErrorModelChip model={model} />}
        </div>
        {parsed.detail && (
          <pre
            data-slot="llm-error-detail"
            className="m-0 max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-lg border border-border-1/70 bg-background/60 px-2.5 py-2 font-mono text-[11.5px] leading-[1.5] text-foreground/90"
          >
            {parsed.detail}
          </pre>
        )}
      </div>
    </div>
  );
}

/** `[maker logo] Model name` beside an error title. */
function ErrorModelChip({ model }: { model: string }): React.JSX.Element {
  return (
    <ModelName
      data-slot="error-model"
      name={formatModelDisplayName(model)}
      model={model}
      size={11}
      title={model}
      className="max-w-[220px] text-micro text-muted-foreground-1"
    />
  );
}
