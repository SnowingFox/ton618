import * as React from "react";
import type { OnboardingWizard } from "./use-onboarding-wizard";

/** The wizard's state, for its own steps. An added step brings what it needs itself. */
export const OnboardingWizardContext = React.createContext<OnboardingWizard | null>(null);

export function useWizard(): OnboardingWizard {
  const wizard = React.useContext(OnboardingWizardContext);
  if (!wizard) throw new Error("useWizard must be used on the onboarding page");
  return wizard;
}
