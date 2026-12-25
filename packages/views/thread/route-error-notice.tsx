import * as React from "react";
import { AlertCircle, ArrowUpRight, KeyRound } from "lucide-react";
import { Button, ModelName, cn, buttonVariants } from "@ton618/ui";
import { formatModelDisplayName } from "./thread-metrics";
import { useOptionalNavigation } from "../navigation";
import { openModelPicker } from "../model-picker/model-picker";

/**
 * Route failures the server classifies (turn.RoutePreflight / classifyRouteFailure): the
 * model's route can't run. Pickers never gate on connection state, so this block is where the
 * user learns why and how to fix it.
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
  title: string;
  /** One sentence of why (the server's message, minus any "Details:" tail). */
  body: string;
  /** The provider's first error line, when the server kept one. */
  detail?: string;
  /** A link (href) or, for Official, the composer's model picker (`pickModel`). */
  action: { label: string; href?: string; pickModel?: boolean };
  /** Other ways out, for somebody whom the first one doesn't help. */
  also?: { label: string; href: string }[];
  /**
   * Nothing is broken, the user just has to choose (e.g. another member's personal key):
   * neutral styling instead of the destructive tint.
   */
  calm?: boolean;
}

/** Official is ton618's own gateway: its failures never point at the user's own key. */
export const OFFICIAL_UNAVAILABLE_BODY = "Official models are temporarily unavailable. Pick another model.";

/** A member's message on a thread whose model is another member's personal key (TON-107). */
export const PERSONAL_ROUTE_NOT_YOURS_BODY =
  "This thread's model uses another member's personal API key, which only runs their own messages. Pick a model of your own to continue.";

export function isRouteError(code?: string): code is RouteErrorCode {
  return (ROUTE_ERROR_CODES as readonly string[]).includes(code?.trim().toLowerCase() ?? "");
}

/** For somebody who has no model that runs in Cloud, the picker alone is no help. */
const WITHOUT_CLOUD_MODEL = [
  { label: "Add an API key", href: "/settings/models" },
  { label: "Connect a computer", href: "/devices" },
];

function subscriptionProvider(message: string): "codex" | "claude" | undefined {
  const low = message.toLowerCase();
  if (low.startsWith("codex") || low.includes("codex subscription")) return "codex";
  if (low.startsWith("claude") || low.includes("claude subscription")) return "claude";
  return undefined;
}

/** Title, body and fix action for a classified route error; undefined for other codes. */
export function routeErrorCopy(code?: string, message?: string): RouteErrorCopy | undefined {
  if (!isRouteError(code)) return undefined;
  const raw = (message ?? "").trim();
  const [head, ...rest] = raw.split(/\n\s*\nDetails:\s*/);
  const body = (head ?? "").trim();
  const detail = rest.join(" ").trim() || undefined;
  const normalized = code.trim().toLowerCase() as RouteErrorCode;
  // The title already says what failed; drop a leading sentence that only repeats it.
  const why = body.replace(/^[^.]*\b(not connected|unavailable)\.\s+/i, "") || body;
  switch (normalized) {
    case "subscription_not_connected": {
      if (body.startsWith("ChatGPT background use is off")) {
        return {
          title: "ChatGPT background use is off",
          body: "Turn on Allow background use for captains, crew and scheduled tasks.",
          action: { label: "Manage ChatGPT", href: "/settings/models?connect=codex" },
        };
      }
      const provider = subscriptionProvider(body);
      const name = provider === "codex" ? "Codex" : provider === "claude" ? "Claude" : "";
      // "Codex is signed out on owner-mac. Run `codex login` on that computer, or …" (TON-130):
      // the CLI on the turn's computer is signed out and there is no web sign-in.
      const signedOut = /^(.+? is signed out on [^.]+)\.\s*([\s\S]*)$/.exec(body);
      if (provider && signedOut) {
        return {
          title: signedOut[1]!,
          body: signedOut[2]?.trim() || `Sign in to ${name} to run this model.`,
          action: { label: `Sign in to ${name}`, href: `/settings/models?connect=${provider}` },
        };
      }
      return {
        title: name ? `${name} subscription not connected` : "Subscription not connected",
        body: why || "Connect the subscription to run this model.",
        action: provider
          ? { label: `Connect ${name}`, href: `/settings/models?connect=${provider}` }
          : { label: "Open Settings > Models", href: "/settings/models" },
      };
    }
    case "official_unavailable":
      // Always our copy, whatever the server sent (older turns persisted "add your own key").
      return {
        title: "Official models unavailable",
        body: OFFICIAL_UNAVAILABLE_BODY,
        action: { label: "Pick another model", pickModel: true },
      };
    case "personal_route_not_yours":
      if (body.startsWith("Only this computer’s owner")) {
        return {
          title: "This sign-in belongs to the computer’s owner",
          body: "Use your own computer or choose another model.",
          action: { label: "Pick a model", pickModel: true },
          calm: true,
        };
      }
      // Always our copy: the server's text may predate it, and the key's owner stays unnamed.
      return {
        title: "Pick your own model",
        body: PERSONAL_ROUTE_NOT_YOURS_BODY,
        action: { label: "Pick a model", pickModel: true },
        calm: true,
      };
    case "route_mismatch":
      // "GPT-6.3 Astra isn't available on Claude Code here. Pick a model to continue." (TON-144)
      return {
        title: body.split(/\.\s/)[0]?.replace(/\.$/, "") || "This model isn't available here",
        body: "Pick a model this harness can run.",
        action: { label: "Pick model", pickModel: true },
        calm: true,
      };
    case "free_models_used_up":
      return {
        title: "Free models are used up for this month",
        body: "No Official model runs until next month, also not with credits. Your own subscriptions and API keys keep working.",
        action: { label: "Pick another model", pickModel: true },
        calm: true,
      };
    case "free_models_too_little":
      return {
        title: "This call costs more than what is left this month",
        body: "A cheaper model may still fit. The picker shows the prices.",
        action: { label: "Pick a cheaper model", pickModel: true },
        calm: true,
      };
    case "cloud_subscription":
      // This is a target restriction, not a failed sign-in. Older turns said “not yet”.
      return {
        title: "Subscription sign-ins aren't supported in Cloud",
        body: "Subscription sign-ins work only on your own computer. For Cloud, add an API key, or connect a computer and run the thread there.",
        action: { label: "Pick a model", pickModel: true },
        also: WITHOUT_CLOUD_MODEL,
        calm: true,
      };
    case "cloud_no_route":
      // TON-209: a sandbox runs only on a model route of yours; the harness never falls back to
      // its own login or built-in free models there.
      return {
        title: "Pick a model for this thread",
        body: "Cloud has no model of its own for you. Add an API key, or connect a computer and run the thread there.",
        action: { label: "Pick a model", pickModel: true },
        also: WITHOUT_CLOUD_MODEL,
        calm: true,
      };
    case "magpie_unavailable":
      return {
        title: "Magpie isn't reachable",
        body: body || "Start Magpie on your computer, or pick another model.",
        action: { label: "Pick model", pickModel: true },
        calm: true,
      };
    case "device_offline":
      return {
        title: body.split(/\.\s/)[0]?.replace(/\.$/, "") || "The device went offline",
        body: "Send again once it's back online.",
        action: { label: "Open devices", href: "/devices" },
        calm: true,
      };
    case "missing_api_key":
      return {
        title: "API key missing",
        body: body || "Add an API key to run this model.",
        action: { label: "Add API key", href: "/settings/models" },
      };
    case "upstream_auth_failed": {
      const provider = subscriptionProvider(body);
      return {
        title: "Sign-in rejected",
        body: body || "The provider rejected the credential.",
        detail,
        action: provider
          ? {
              label: `Reconnect ${provider === "codex" ? "Codex" : "Claude"}`,
              href: `/settings/models?connect=${provider}`,
            }
          : { label: "Open Settings > Models", href: "/settings/models" },
      };
    }
  }
}

export function RouteErrorNotice({
  code,
  message,
  model,
}: {
  code?: string;
  message?: string;
  /** The turn's model key; shown with its maker logo so the user sees which model failed. */
  model?: string;
}): React.JSX.Element | null {
  const copy = routeErrorCopy(code, message);
  if (!copy) return null;
  return (
    <div
      data-slot="route-error-notice"
      data-code={code}
      data-tone={copy.calm ? "calm" : "error"}
      className={cn(
        "mx-[var(--ui-tool-call-card-outdent)] flex items-start gap-2.5 rounded-xl border border-border-1 px-3.5 py-2.5 text-caption",
        copy.calm ? "bg-section/50" : "bg-destructive-soft/30",
      )}
    >
      {copy.calm ? (
        <KeyRound className="mt-0.5 size-4 shrink-0 text-muted-foreground-1" />
      ) : (
        <AlertCircle className="mt-0.5 size-4 shrink-0 text-destructive" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex flex-col gap-0.5">
          <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5">
            <span className={cn("font-medium", copy.calm ? "text-foreground" : "text-destructive")}>{copy.title}</span>
            {model?.trim() && <ErrorModelChip model={model} />}
          </span>
          <span className="text-foreground/85">{withInlineCode(copy.body)}</span>
          {copy.detail && (
            <span className="break-words font-mono text-micro text-muted-foreground-2">
              {copy.detail}
            </span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2 pt-0.5">
          {copy.action.pickModel ? (
            <Button variant="outline" type="button" size="xs" onClick={() => openModelPicker()}>
              {copy.action.label}
            </Button>
          ) : (
            <LinkButton label={copy.action.label} href={copy.action.href ?? "/settings/models"} />
          )}
          {copy.also?.map((link) => <LinkButton key={link.href} {...link} />)}
        </div>
      </div>
    </div>
  );
}

function LinkButton({ label, href }: { label: string; href: string }): React.JSX.Element {
  const nav = useOptionalNavigation();
  const content = (
    <>
      {label}
      <ArrowUpRight className="size-3" />
    </>
  );
  return nav ? (
    <Button variant="outline" type="button" size="xs" onClick={() => nav.push(href)}>
      {content}
    </Button>
  ) : (
    <a href={href} className={buttonVariants({ variant: "outline", size: "xs" })}>
      {content}
    </a>
  );
}

/** Renders `backtick` spans (CLI commands in route copy) as inline code. */
function withInlineCode(text: string): React.ReactNode {
  const parts = text.split(/`([^`]+)`/);
  if (parts.length === 1) return text;
  return parts.map((part, i) =>
    i % 2 === 1 ? (
      <code key={i} className="rounded bg-secondary/80 px-1 py-px font-mono text-[0.92em]">
        {part}
      </code>
    ) : (
      part
    ),
  );
}

/** `[maker logo] Model name` beside an error title. */
export function ErrorModelChip({ model }: { model: string }): React.JSX.Element {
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
