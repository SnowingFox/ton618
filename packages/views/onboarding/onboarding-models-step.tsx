import * as React from "react";
import { useShownModelPanels } from "./onboarding-model-panels";
import {
  OnboardingByokCard,
  OnboardingModelPanelSkeleton,
  OnboardingModelsSubscriptionsPanel,
  type OnboardingModelsStepProps,
} from "./onboarding-models-default";

export {
  OnboardingByokCard,
  OnboardingModelPanelSkeleton,
  OnboardingModelsSubscriptionsPanel,
  type OnboardingModelsStepProps,
};

export function OnboardingModelsStep(props: OnboardingModelsStepProps): React.JSX.Element {
  const panels = useShownModelPanels();
  return (
    <div className="flex flex-col gap-5">
      {panels.all().map((entry) =>
        panels.unsure(entry) ? (
          <OnboardingModelPanelSkeleton key={entry.id} />
        ) : (
          <entry.Panel key={entry.id} {...props} />
        ),
      )}
    </div>
  );
}
