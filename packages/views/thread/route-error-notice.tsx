import * as React from "react";
import { Notice, NoticeAction } from "@ton618/ui";
import { formatModelDisplayName } from "./thread-metrics";
import { useOptionalNavigation } from "../navigation";
import { openModelPicker } from "../model-picker/model-picker";
import { useThreadReadOnly } from "./thread-read-only";

/**
 * Route failures the server classifies (turn.RoutePreflight / classifyRouteFailure): the
 * model's route can't run. Pickers never gate on connection state, so this line is where the
 * person learns why and how to fix it: one sentence and one action (TON-535).
 */
export const ROUTE_ERROR_CODES = [
  "subscription_not_connected",
  "official_unavailable",
  "missing_api_key",
  "upstream_auth_failed",
  "personal_route_not_yours",
  "route_mismatch",
  "magpie_unavailable",
  "device_offline",
  /** A cloud turn with no model route the sandbox can use (TON-209). */
  "cloud_no_route",
  "cloud_subscription",
  /** Official models (TON-490): the month has cost what the service allows, or this call costs more than what is left. */
  "free_models_used_up",
  "free_models_too_little",
] as const;
export type RouteErrorCode = (typeof ROUTE_ERROR_CODES)[number];

export interface RouteErrorCopy {
  /** The line. */
  title: string;
  /** What is good to know but asks for nothing: a tooltip on the line. */
  hint?: string;
  /** The provider's first error line, when the server kept one. */
  detail?: string;
  /** A link (href), the composer's model picker (`pickModel`), or the turn sent again (`retry`). */
  action: { label: string; href?: string; pickModel?: boolean; retry?: boolean };
  /** Nothing is broken, the person just has to choose (e.g. another member's personal key). */
  calm?: boolean;
}

export function isRouteError(code?: string): code is RouteErrorCode {
  return (ROUTE_ERROR_CODES as readonly string[]).includes(code?.trim().toLowerCase() ?? "");
}

function subscriptionProvider(message: string): "codex" | "claude" | undefined {
  const low = message.toLowerCase();
  if (low.startsWith("codex") || low.includes("codex subscription")) return "codex";
  if (low.startsWith("claude") || low.includes("claude subscription")) return "claude";
  return undefined;
}

const PICK_MODEL = { label: "Pick a model", pickModel: true };
const ADD_KEY = { label: "Add an API key", href: "/settings/models" };

/** The line, its tooltip and its one action for a classified route error; undefined for other codes. */
export function routeErrorCopy(code?: string, message?: string): RouteErrorCopy | undefined {
  if (!isRouteError(code)) return undefined;
  const raw = (message ?? "").trim();
  const [head, ...rest] = raw.split(/\n\s*\nDetails:\s*/);
  const body = (head ?? "").trim();
  const detail = rest.join(" ").trim() || undefined;
  /** The server's first sentence says what happened. What to do then is the button. */
  const first = body.split(/\.(?:\s|$)/)[0]!.trim();
  switch (code.trim().toLowerCase() as RouteErrorCode) {
    case "subscription_not_connected": {
      if (body.startsWith("ChatGPT background use is off")) {
        return {
          title: "ChatGPT background use is off",
          hint: "Captains, crew and scheduled tasks need it.",
          action: { label: "Manage ChatGPT", href: "/settings/models?connect=codex" },
        };
      }
      const provider = subscriptionProvider(body);
      const name = provider === "codex" ? "Codex" : "Claude";
      // "Codex is signed out on owner-mac. Run `codex login` on that computer, or …" (TON-130):
      // the CLI on the turn's computer is signed out and there is no web sign-in.
      if (provider && /^.+? is signed out on /.test(body)) {
        return {
          title: first,
          hint: body.slice(first.length + 1).replaceAll("`", "").trim() || undefined,
          action: { label: `Sign in to ${name}`, href: `/settings/models?connect=${provider}` },
        };
      }
      return provider
        ? { title: `${name} isn't connected`, action: { label: `Connect ${name}`, href: `/settings/models?connect=${provider}` } }
        : { title: "The subscription isn't connected", action: { label: "Open Settings > Models", href: "/settings/models" } };
    }
    case "official_unavailable":
      // Always our copy, whatever the server sent (older turns persisted "add your own key"): Official is ton618's own
      // gateway, so its failures never point at the person's own key.
      return { title: "Official models are unavailable", action: { label: "Pick another model", pickModel: true } };
    case "personal_route_not_yours":
      if (body.startsWith("Only this computer’s owner")) {
        return { title: "This sign-in belongs to the computer’s owner", hint: "Use your own computer, or pick another model.", action: PICK_MODEL, calm: true };
      }
      // Always our copy: the server's text may predate it, and the key's owner stays unnamed.
      return { title: "This model uses somebody else's key", hint: "The key only runs their own messages.", action: PICK_MODEL, calm: true };
    case "route_mismatch":
      // "GPT-6.3 Astra isn't available on Claude Code here. Pick a model to continue." (TON-144)
      return { title: first || "This model isn't available here", action: { label: "Pick model", pickModel: true }, calm: true };
    case "free_models_used_up":
      return {
        title: "Free models are used up for this month",
        hint: "No Official model runs until next month, also not with credits. Your own subscriptions and API keys keep working.",
        action: { label: "Pick another model", pickModel: true },
        calm: true,
      };
    case "free_models_too_little":
      return {
        title: "This costs more than is left this month",
        hint: "A cheaper model may still fit. The picker shows the prices.",
        action: { label: "Pick a cheaper model", pickModel: true },
        calm: true,
      };
    // Both have their line in Cloud (cloud-problem.ts). These are for a turn that nothing shows to be one there.
    case "cloud_subscription":
      return { title: "Claude and Codex sign-ins don't work in Cloud", hint: "They work on your own computer.", action: ADD_KEY, calm: true };
    case "cloud_no_route":
      return { title: "This thread has no model that runs in Cloud", action: ADD_KEY, calm: true };
    case "magpie_unavailable":
      return {
        title: "Magpie isn't reachable",
        hint: body || "It has to run on your computer.",
        action: { label: "Pick model", pickModel: true },
        calm: true,
      };
    case "device_offline":
      return { ...deviceAway(body), action: { label: "Retry", retry: true }, calm: true };
    case "missing_api_key":
      return { title: first || "The API key is missing", action: { label: "Add API key", href: "/settings/models" } };
    case "upstream_auth_failed": {
      const provider = subscriptionProvider(body);
      return {
        // "Claude rejected the sign-in (expired or revoked)"
        title: first.replace(/\s*\([^)]*\)$/, "") || "The sign-in was rejected",
        hint: /\(expired or revoked\)/.test(first) ? "It has expired or was revoked." : undefined,
        detail,
        action: provider
          ? { label: "Reconnect", href: `/settings/models?connect=${provider}` }
          : { label: "Open Settings > Models", href: "/settings/models" },
      };
    }
  }
}

/** What the server says about a computer that went away (device_wait.go, device_connection.go). */
function deviceAway(body: string): { title: string; hint?: string } {
  const [, name, how, rest = ""] = /^(.+?) (went offline|lost its connection)\b([\s\S]*)$/.exec(body) ?? [];
  if (!name) return { title: "The computer went offline", hint: "Try again once it's back online." };
  const title = `${name === "this computer" ? "This computer" : name} ${how}`;
  // The agent may be at work there, and a Retry would do it twice: only the person can look.
  if (/may or may not have begun/.test(rest)) return { title: `${title}. The agent may have begun, so check the result first.` };
  const started = /before the agent started/.test(rest) ? "The agent had not started." : "The agent stopped.";
  return { title, hint: `${started} Try again once it's back online.` };
}

export function RouteErrorNotice({ code, message, model, onRetry, retrying = false }: {
  code?: string;
  message?: string;
  /** The turn's model key. The tooltip names it: the composer may have another one by now. */
  model?: string;
  /** Only for a line that has Retry in it, and only when the turn can be sent again. */
  onRetry?: () => void;
  retrying?: boolean;
}): React.JSX.Element | null {
  const nav = useOptionalNavigation();
  const readOnly = useThreadReadOnly();
  const copy = routeErrorCopy(code, message);
  if (!copy) return null;
  const { label, href, pickModel, retry } = copy.action;
  const name = model?.trim() && !retry ? formatModelDisplayName(model) : "";
  const act = retry ? onRetry : pickModel ? () => openModelPicker() : nav && href ? () => nav.push(href) : undefined;
  return (
    <Notice
      data-slot="route-error-notice"
      data-code={code}
      tone={copy.calm ? "neutral" : "error"}
      hint={[copy.hint, name && !copy.title.includes(name) && `Model: ${name}`].filter(Boolean).join(" ") || undefined}
      details={copy.detail ? [{ label: "Message", value: copy.detail }] : undefined}
      action={act && !readOnly && <NoticeAction onClick={act} disabled={retry && retrying}>{retry && retrying ? "Retrying" : label}</NoticeAction>}
    >
      {copy.title}
    </Notice>
  );
}
