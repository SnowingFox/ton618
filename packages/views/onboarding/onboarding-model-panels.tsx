import * as React from "react";
import { extendableList, type ListEntry, type ListView } from "../common/extendable-list";
import {
  OnboardingByokCard,
  OnboardingModelsSubscriptionsPanel,
  type OnboardingModelsStepProps,
} from "./onboarding-models-default";

/** Props passed to every panel rendered in the Onboarding Models step. */
export type OnboardingModelPanelProps = OnboardingModelsStepProps;

/**
 * One panel or card rendered in the Onboarding "Models" step. Another package adds one, or puts
 * it in the place of `"subscriptions"` or `"byok"`, with `onboardingModelPanels.add({ … })`.
 */
export interface OnboardingModelPanel extends ListEntry {
  /**
   * Optional hook deciding whether this panel is shown for the current user/server.
   * - `true` (or left out): shown, replacing any entry named in `replaces`.
   * - `false`: hidden, and the entry it replaced comes back in its place.
   * - `undefined`: still loading; a placeholder stands in for it so nothing flashes.
   */
  useShown?: () => boolean | undefined;
  Panel: React.ComponentType<OnboardingModelPanelProps>;
}

/**
 * Panels shown on the Onboarding "Models" step, in their fixed order. Built-in entries:
 * - `"subscriptions"` (order 10): step header, local relay & subscription rows, Other ways.
 * - `"byok"` (order 20): inline API key (BYOK) card.
 */
export const onboardingModelPanels = extendableList<OnboardingModelPanel>([
  {
    id: "subscriptions",
    order: 10,
    Panel: OnboardingModelsSubscriptionsPanel,
  },
  {
    id: "byok",
    order: 20,
    Panel: OnboardingByokCard,
  },
]);

/** The active Models onboarding panels as this person sees them. */
export interface ShownModelPanels extends ListView<OnboardingModelPanel> {
  /** It isn't known yet whether this panel is shown. */
  unsure(entry: OnboardingModelPanel): boolean;
}

export function modelPanelsWhere(
  shown: (entry: OnboardingModelPanel) => boolean | undefined,
): ShownModelPanels {
  return {
    ...onboardingModelPanels.without((entry) => shown(entry) === false),
    unsure: (entry) => shown(entry) === undefined,
  };
}

export function useShownModelPanels(): ShownModelPanels {
  const [entries] = React.useState(onboardingModelPanels.every); // kept: each may bring a hook
  const answers = new Map<OnboardingModelPanel, boolean | undefined>();
  for (const entry of entries) answers.set(entry, entry.useShown ? entry.useShown() : true);
  return modelPanelsWhere((entry) => !answers.has(entry) || answers.get(entry));
}
