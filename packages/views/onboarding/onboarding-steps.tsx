import * as React from "react";
import { useLimitsHold } from "@ton618/core";
import { extendableList, type ListEntry } from "../common/extendable-list";
import { StepHeader } from "./bare-route-chrome";
import { OnboardingDeviceStep } from "./onboarding-device-step";
import { OnboardingGitHubStep } from "./onboarding-github-step";
import { ONBOARDING_STEPS, STEP_NAMES, type OnboardingStepId } from "./onboarding-model";
import { OnboardingModelsStep } from "./onboarding-models-step";
import { OnboardingPlanStep } from "./onboarding-plan-step";
import { useWizard } from "./onboarding-wizard-context";
import { OnboardingProfileStep, OnboardingWorkspaceStep } from "./onboarding-workspace-steps";

export interface OnboardingStepProps {
  /**
   * Goes to the next step, or finishes on the last one. It counts for this visit only: once the person has left the step,
   * finished, or somebody else is signed in, it does nothing, also when they are back on the step.
   */
  onNext: () => void;
}

/** One step of /onboarding. */
export interface OnboardingStep extends ListEntry {
  /** Also its address: `/onboarding?step=<id>`. A step that leaves the site to sign in comes back to it; the draft is kept. */
  id: string;
  /** After "Step n of N". */
  name: string;
  /**
   * A hook: whether this person gets the step. undefined = not known yet: it isn't counted, and nobody is moved when the
   * answer comes. Whoever is on a step stays there until they leave it. Left out, it is shown.
   */
  useShown?: () => boolean | undefined;
  /** A hook: "Skip for now" until it is true, then "Continue". Left out, there is nothing to skip: "Continue". */
  useDone?: () => boolean | undefined;
  Step: React.ComponentType<OnboardingStepProps>;
}

function WorkspaceStep(): React.JSX.Element {
  const w = useWizard();
  return (
    <OnboardingWorkspaceStep
      workspaceKind={w.workspaceKind}
      onWorkspaceKindChange={w.setWorkspaceKind}
      workspaceName={w.workspaceName}
      onWorkspaceNameChange={w.setWorkspaceName}
      defaultThreadVisibility={w.defaultThreadVisibility}
      onDefaultThreadVisibilityChange={w.setDefaultThreadVisibility}
    />
  );
}

function ProfileStep(): React.JSX.Element {
  const w = useWizard();
  return (
    <OnboardingProfileStep
      avatarUrl={w.authMe?.avatarUrl}
      email={w.authMe?.email}
      githubLogin={w.authMe?.githubLogin}
      displayName={w.displayName}
      onDisplayNameChange={w.setDisplayName}
      workspaceKind={w.workspaceKind}
      workspaceName={w.workspaceName}
      onWorkspaceNameChange={w.setWorkspaceName}
    />
  );
}

function DeviceStep(): React.JSX.Element {
  const w = useWizard();
  return (
    <div className="flex flex-col gap-5">
      <StepHeader
        title="Set up a device"
        description="Run threads on your own computer or server, with the tools and logins already there. Optional: Cloud works without one."
      />
      <OnboardingDeviceStep onAdded={() => w.setDeviceAdded(true)} />
    </div>
  );
}

function ModelsStep({ onNext }: OnboardingStepProps): React.JSX.Element {
  const w = useWizard();
  return (
    <OnboardingModelsStep
      isDesktop={w.platform.isDesktop}
      os={w.platform.os}
      hasLocalProbe={Boolean(w.platform.probeLocalAuth)}
      hasDesktopAuth={Boolean(w.platform.desktopAuth)}
      desktopDownloadUrl={w.desktopDownloadUrl}
      magpieFound={w.magpieFound}
      probeState={w.probeState}
      desktopSources={w.desktopSources}
      onRescan={() => void w.runLocalAuthProbe()}
      onConnectSource={(id, name) => void w.handleConnectSource(id, name)}
      onEnrollRelay={() => void w.handleEnrollRelay()}
      byokOpen={w.byokOpen}
      onToggleByok={() => w.setByokOpen((v) => !v)}
      byokPresetId={w.byokPresetId}
      onByokPresetChange={w.setByokPresetId}
      byokScope={w.byokScope}
      onByokScopeChange={w.setByokScope}
      byokApiKey={w.byokApiKey}
      onByokApiKeyChange={w.setByokApiKey}
      savedByokLabels={w.savedByokLabels}
      savingByok={w.savingByok}
      onSaveByok={w.handleSaveByok}
      onNext={onNext}
    />
  );
}

function EssentialsStep(): React.JSX.Element {
  const w = useWizard();
  return (
    <OnboardingGitHubStep
      codeProvider={w.codeProvider}
      githubConnected={w.githubConnected}
      githubAvailable={w.githubAvailable}
      githubLogin={w.githubLogin}
      githubConnectHref={w.githubConnectHref}
      githubConnecting={w.githubConnecting}
      isGithubExternalInstall={w.isGithubExternalInstall}
      onStartGitHubConnect={w.startGitHubConnect}
      themeMode={w.themeMode}
      onThemeModeChange={w.setThemeMode}
      bgEffect={w.bgEffect}
      onBgEffectChange={w.setBgEffect}
      workspaceKind={w.workspaceKind}
      inviteInput={w.inviteInput}
      onInviteInputChange={w.setInviteInput}
      onCommitInviteTokens={w.commitInviteTokens}
      inviteEmails={w.inviteEmails}
      onRemoveInviteEmail={(em) => w.setInviteEmails((prev) => prev.filter((x) => x !== em))}
      isDesktop={w.platform.isDesktop}
      os={w.platform.os}
      relayOnline={w.probeState.relayOnline}
      desktopDownloadUrl={w.desktopDownloadUrl}
    />
  );
}

function PlanStep(): React.JSX.Element {
  const w = useWizard();
  return (
    <OnboardingPlanStep
      loading={w.billingLoading}
      included={w.included}
      includedPlanName={w.includedPlanName}
      official={w.official}
      paidPlansAvailable={w.paidPlansAvailable}
      interval={w.interval}
      onIntervalChange={w.setInterval}
      serverPlansById={w.serverPlansById}
      submittingPlan={w.submittingPlan}
      onSelectPlan={(planId) => void w.handleSelectPlan(planId)}
    />
  );
}

const own = (id: OnboardingStepId, Step: OnboardingStep["Step"], more?: Partial<OnboardingStep>): OnboardingStep => ({
  id,
  name: STEP_NAMES[ONBOARDING_STEPS[id] - 1]!,
  order: ONBOARDING_STEPS[id] * 10,
  Step,
  ...more,
});

const OWN_STEPS: readonly OnboardingStep[] = [
  own("workspace", WorkspaceStep),
  own("profile", ProfileStep),
  own("device", DeviceStep, { useDone: () => useWizard().deviceAdded }),
  own("models", ModelsStep),
  own("github", EssentialsStep),
  own("plan", PlanStep, { useShown: useLimitsHold }),
];

/**
 * The steps of /onboarding: workspace (order 10), profile (20), device (30), models (40), github (50) and plan (60).
 * Another package adds one, or puts it in the place of another, with `onboardingSteps.add({ … })`. The last step finishes
 * onboarding, whichever it is; buying a plan finishes it at once, because the checkout leaves the page.
 */
export const onboardingSteps = extendableList<OnboardingStep>(OWN_STEPS);

/** Which of the wizard's own steps this is; null for an added one, also when it has the id of one of them. */
export const ownStepId = (step: OnboardingStep): OnboardingStepId | null =>
  OWN_STEPS.includes(step) ? (step.id as OnboardingStepId) : null;

/** What every step's `useDone` says. All are asked each time, so the footer's buttons stay in place between steps. */
export function useStepsDone(): (step: OnboardingStep) => boolean | undefined {
  const [steps] = React.useState(onboardingSteps.every); // kept: each may bring a hook
  const answers = new Map<OnboardingStep, boolean | undefined>();
  for (const step of steps) answers.set(step, step.useDone ? step.useDone() : true);
  return (step) => answers.get(step);
}
