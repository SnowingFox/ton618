import * as React from "react";
import { useLimitsHold } from "@ton618/core";
import { Skeleton, cn } from "@ton618/ui";
import { MagpieGuideHost } from "../setup/magpie-guide";
import { BARE_PANEL_CLASS, BareRouteBackdrop, BareRouteTopBar } from "./bare-route-chrome";
import { useOnboardingReader, type OnboardingReader } from "./onboarding-reader";
import { ONBOARDING_STEPS } from "./onboarding-model";
import { OnboardingModelPanelSkeleton } from "./onboarding-models-default";
import { useStepsDone } from "./onboarding-steps";
import { OnboardingWizardContext } from "./onboarding-wizard-context";
import { OnboardingFooter, OnboardingStepProgress } from "./onboarding-wizard-nav";
import { useOnboardingWizard, type OnboardingWizard } from "./use-onboarding-wizard";

export { ONBOARDING_STEPS };

/**
 * /onboarding: the monochrome TON 618 onboarding wizard. Its steps are `onboardingSteps`: Workspace,
 * Profile, Device, Subscriptions/BYOK, Essentials (with the Git host) and Plan, and what another package adds.
 */
export function OnboardingPage(): React.JSX.Element {
  // It holds a step and what was typed: another person or workspace starts with neither.
  const reader = useOnboardingReader();
  return <ReaderOnboarding key={reader.id} reader={reader} />;
}

function ReaderOnboarding({ reader }: { reader: OnboardingReader }): React.JSX.Element {
  const w = useOnboardingWizard(reader);
  const { Step } = w.current;

  return (
    <div className="relative flex min-h-dvh w-full flex-col overflow-x-hidden bg-bg text-foreground">
      {/* Quiet monochrome Bayer dither backdrop; the centre stays clear so the panel leads */}
      <BareRouteBackdrop />

      {/* Top bar */}
      <BareRouteTopBar onSignOut={w.handleSignOut} signingOut={w.signingOut} />
      {/* The Magpie guide sheet (the shell isn't mounted on this bare route). */}
      <MagpieGuideHost />

      {/* Main centered wizard panel */}
      <main className="relative z-10 flex flex-1 flex-col items-center justify-center px-3 pt-2 pb-8 sm:px-4 sm:py-10">
        <div
          className={cn(
            BARE_PANEL_CLASS,
            "transition-[max-width] duration-200",
            w.stepId === "plan" ? "max-w-[880px]" : "max-w-[560px]",
          )}
        >
          {/* Step progress: integrated into the panel header */}
          {w.stepPending ? (
            <div className="flex items-center justify-between gap-4 px-5 pt-5 sm:px-7 sm:pt-6">
              <Skeleton className="h-4 w-32 rounded-[3px]" />
              <Skeleton className="h-1 w-28 rounded-full" />
            </div>
          ) : (
            <OnboardingStepProgress
              step={w.stepNumber}
              total={w.totalSteps}
              stepName={w.stepName}
              canAdvance={w.canAdvance}
              onSelectStep={w.goToStep}
            />
          )}

          <OnboardingWizardContext.Provider value={w}>
            <div className="flex flex-col gap-6 px-5 pt-4 pb-6 sm:px-7 sm:pb-7">
              {w.stepPending ? <OnboardingModelPanelSkeleton /> : <Step key={w.current.id} onNext={w.goNext} />}
            </div>

            {/* Footer actions */}
            <StepFooter wizard={w} />
          </OnboardingWizardContext.Provider>
        </div>
      </main>
    </div>
  );
}

/** Below the provider: a step's `useDone` may read the wizard. */
function StepFooter({ wizard: w }: { wizard: OnboardingWizard }): React.JSX.Element {
  const doneOf = useStepsDone();
  const limits = useLimitsHold();
  return (
    <OnboardingFooter
      step={w.stepNumber}
      stepId={w.stepId}
      done={w.stepPending ? undefined : doneOf(w.current)}
      isLast={w.isLast}
      canAdvance={w.canAdvance}
      official={w.official && limits}
      included={w.included}
      billingLoading={w.billingLoading}
      submittingPlan={w.submittingPlan}
      onBack={w.goBack}
      onNext={w.goNext}
    />
  );
}
