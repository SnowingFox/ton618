import type { LocalAuthProbeResult } from "@galaxia/core";
import type { SetupStateKind } from "@galaxia/ui";

/**
 * Onboarding step 3 on the desktop app (TON-146 R1): what the local probe found and what the
 * user may do about it. Magpie on this computer is used automatically once this computer is
 * added (state only). A Claude Code / Codex login is only *found*: one Connect click makes it
 * serve this user's threads.
 */
export type OnboardingSourceId = "magpie" | "claude" | "codex";

export interface OnboardingSourceRow {
  id: OnboardingSourceId;
  name: string;
  state: SetupStateKind;
  label: string;
  detail?: string;
  /** The one action: Connect a found login, or Add this computer (which brings Magpie). */
  action: "connect" | "add_computer" | null;
}

export function resolveOnboardingSources(
  probe: LocalAuthProbeResult | null,
  opts: {
    /** This computer is added (relay online / Local mode). */
    computerAdded: boolean;
    /** Providers this user already connected (Connect clicked or web sign-in). */
    connected: ReadonlySet<string>;
    /** Providers whose Connect is in flight. */
    connecting?: ReadonlySet<string>;
  },
): OnboardingSourceRow[] {
  const magpie: OnboardingSourceRow = (() => {
    const reachable = Boolean(probe?.magpie.reachable);
    const models = probe?.magpie.modelCount;
    if (!reachable) {
      return { id: "magpie", name: "Magpie", state: "missing", label: "Not running", action: null };
    }
    if (!opts.computerAdded) {
      return {
        id: "magpie",
        name: "Magpie",
        state: "found",
        label: "Found on this computer",
        detail: "used once this computer is added",
        action: "add_computer",
      };
    }
    return {
      id: "magpie",
      name: "Magpie",
      state: "connected",
      label: "Connected",
      detail: models ? `${models} models` : undefined,
      action: null,
    };
  })();

  const cli = (
    id: "claude" | "codex",
    name: string,
    login: LocalAuthProbeResult["codex"] | undefined,
    command: string,
  ): OnboardingSourceRow => {
    const signedIn = login?.login === "subscription" || login?.login === "api-key";
    const plan = login?.plan ? `${login.plan} plan` : login?.login === "api-key" ? "API key" : undefined;
    if (opts.connected.has(id)) {
      return { id, name, state: "connected", label: "Connected", detail: plan, action: null };
    }
    if (opts.connecting?.has(id)) {
      return { id, name, state: "working", label: "Connecting", action: null };
    }
    if (signedIn) {
      return { id, name, state: "found", label: "Found on this computer", detail: plan, action: "connect" };
    }
    if (login?.login === "signed-out") {
      return { id, name, state: "signed_out", label: "Signed out", detail: `run ${command}`, action: null };
    }
    return { id, name, state: "missing", label: "Not installed", action: null };
  };

  // Fixed order: rows never jump when the probe returns.
  return [
    magpie,
    cli("claude", "Claude Code", probe?.claudeCode, "claude login"),
    cli("codex", "Codex", probe?.codex, "codex login"),
  ];
}
