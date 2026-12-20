import type { ProviderConfig, QuotaWindow } from "@ton618/core";
import {
  describeSubscription,
  exhaustedUntil,
  type SubscriptionView,
} from "./model-catalog";
import { formatHostFromUrl } from "./provider-presets";

export function findQuotaWindow(
  windows: readonly QuotaWindow[],
  target: "5h" | "7d",
): QuotaWindow | undefined {
  if (target === "5h") {
    return windows.find(
      (w) =>
        w.id === "5h" ||
        w.windowMinutes === 300 ||
        /\b5h\b|5\s*hour/i.test(w.label),
    );
  }
  return windows.find(
    (w) =>
      w.id === "7d" ||
      w.windowMinutes === 10080 ||
      /\b7d\b|7\s*day/i.test(w.label),
  );
}

export function formatPlanTierLabel(planTier?: string): string {
  const trimmed = planTier?.trim();
  if (!trimmed) return "";
  const capitalized = trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
  return /plan$/i.test(capitalized) ? capitalized : `${capitalized} plan`;
}

export function formatSubscriptionHeading(
  sub: SubscriptionView,
  foundOn?: string,
): {
  title: string;
  subtitle: string;
} {
  if (sub.found) {
    // Same shape as a connected row (account, then provider · plan), so Connect changes only
    // the state line.
    const account =
      sub.accountLabel && sub.accountLabel.trim().toLowerCase() !== "default"
        ? sub.accountLabel
        : "";
    const plan = sub.planTier ? formatPlanTierLabel(sub.planTier) : "";
    return account
      ? { title: account, subtitle: [sub.label, plan].filter(Boolean).join(" · ") }
      : { title: sub.label, subtitle: plan || `Signed in on ${foundOn ?? "a device"}` };
  }
  if (!sub.disconnected && sub.authState === "signed_out") {
    return {
      title: sub.label,
      subtitle: "CLI signed out on this computer",
    };
  }
  if (sub.disconnected) {
    return {
      title: sub.label,
      subtitle: "Off. Not used until you connect it.",
    };
  }
  const until = exhaustedUntil(sub.windows);
  const hasRealAccount =
    Boolean(sub.accountLabel) &&
    sub.accountLabel!.trim().toLowerCase() !== "default";

  if (hasRealAccount) {
    const subParts: string[] = [sub.label];
    if (until) {
      subParts.push(`Used up until ${until}`);
    } else if (sub.planTier) {
      subParts.push(formatPlanTierLabel(sub.planTier));
    } else if (sub.authState === "api_key") {
      subParts.push("API key");
    } else if (sub.authState === "subscription") {
      subParts.push("Subscription");
    }
    if (sub.balance) subParts.push(sub.balance);
    return {
      title: sub.accountLabel!,
      subtitle: subParts.join(" · "),
    };
  }

  return {
    title: sub.label,
    subtitle: until ? `Used up until ${until}` : describeSubscription(sub),
  };
}

export function formatProviderSubtitle(prov: ProviderConfig): string {
  const parts: string[] = [];
  const modelCount = prov.models?.length ?? 0;
  if (modelCount > 0) {
    parts.push(`Serves ${modelCount} ${modelCount === 1 ? "model" : "models"}`);
  }
  const host = formatHostFromUrl(prov.baseUrl);
  if (host) {
    parts.push(host);
  }
  if (prov.apiKeyHint) {
    parts.push(`key ${prov.apiKeyHint}`);
  } else if (prov.hasApiKey) {
    parts.push("key configured");
  }
  if (parts.length === 0) {
    parts.push(prov.kind || "Custom endpoint");
  }
  return parts.join(" · ");
}

export function sourceDisplayLabel(src: string): string {
  switch (src) {
    case "magpie":
      return "Magpie gateway";
    case "cli":
      return "Local CLI";
    case "live":
      return "Live probe";
    default:
      return src;
  }
}

/** "MacBook Pro" for a paired device, "this computer" for the server's own node. */
export function foundOnLabel(
  sub: Pick<SubscriptionView, "found" | "foundNodeIds">,
  nodes: ReadonlyMap<string, { name: string; embedded: boolean }>,
): string | undefined {
  if (!sub.found) return undefined;
  const ids = sub.foundNodeIds ?? [];
  const names = ids
    .map((id) => nodes.get(id))
    .filter((n): n is { name: string; embedded: boolean } => Boolean(n))
    .map((n) => (n.embedded ? "this computer" : n.name));
  if (names.length === 0) return "this computer";
  if (names.length === 1) return names[0];
  return `${names[0]} +${names.length - 1}`;
}
