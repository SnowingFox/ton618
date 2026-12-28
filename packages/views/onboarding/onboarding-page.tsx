import * as React from "react";
import { cn } from "@ton618/ui";
import { OnboardingDeviceStep } from "./onboarding-device-step";
import { MagpieGuideHost } from "../setup/magpie-guide";
import {
  BARE_PANEL_CLASS,
  BareRouteBackdrop,
  BareRouteTopBar,
  StepHeader,
} from "./bare-route-chrome";
import { ONBOARDING_STEPS } from "./onboarding-model";
import { OnboardingProfileStep, OnboardingWorkspaceStep } from "./onboarding-workspace-steps";
import { OnboardingModelsStep } from "./onboarding-models-step";
import { OnboardingGitHubStep } from "./onboarding-github-step";
import { OnboardingPlanStep } from "./onboarding-plan-step";
import { OnboardingFooter, OnboardingStepProgress } from "./onboarding-wizard-nav";
import { useOnboardingWizard } from "./use-onboarding-wizard";

export { ONBOARDING_STEPS };
const S = ONBOARDING_STEPS;

/**
 * /onboarding: 6-step monochrome TON 618 onboarding wizard covering Workspace,
 * Profile, Device, Subscriptions/BYOK, Essentials (with the Git host), and Plan.
 */
export function OnboardingPage(): React.JSX.Element {
  const w = useOnboardingWizard();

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
            w.step === S.plan ? "max-w-[880px]" : "max-w-[560px]",
          )}
        >
          {/* Step progress: integrated into the panel header */}
          <OnboardingStepProgress
            step={w.step}
            stepName={w.stepName}
            canAdvance={w.canAdvance}
            onSelectStep={w.setStep}
          />

          <div className="flex flex-col gap-6 px-5 pt-4 pb-6 sm:px-7 sm:pb-7">
            {w.step === 1 && (
              <OnboardingWorkspaceStep
                workspaceKind={w.workspaceKind}
                onWorkspaceKindChange={w.setWorkspaceKind}
                workspaceName={w.workspaceName}
                onWorkspaceNameChange={w.setWorkspaceName}
                defaultThreadVisibility={w.defaultThreadVisibility}
                onDefaultThreadVisibilityChange={w.setDefaultThreadVisibility}
              />
            )}

            {w.step === 2 && (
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
            )}

            {w.step === S.device && (
              <div className="flex flex-col gap-5">
                <StepHeader
                  title="Set up a device"
                  description="Run threads on your own computer or server, with the tools and logins already there. Optional: Cloud works without one."
                />
                <OnboardingDeviceStep onAdded={() => w.setDeviceAdded(true)} />
              </div>
            )}

            {w.step === S.models && (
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
                onNext={w.goNext}
              />
            )}

            {w.step === S.github && (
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
                onRemoveInviteEmail={(em) =>
                  w.setInviteEmails((prev) => prev.filter((x) => x !== em))
                }
                isDesktop={w.platform.isDesktop}
                os={w.platform.os}
                relayOnline={w.probeState.relayOnline}
                desktopDownloadUrl={w.desktopDownloadUrl}
              />
            )}

            {w.step === S.plan && (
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
            )}
          </div>

          {/* Footer actions */}
          <OnboardingFooter
            step={w.step}
            canAdvance={w.canAdvance}
            deviceAdded={w.deviceAdded}
            official={w.official}
            included={w.included}
            billingLoading={w.billingLoading}
            submittingPlan={w.submittingPlan}
            onBack={w.goBack}
            onNext={w.goNext}
            onFinishFree={() => void w.handleFinishFree()}
          />
        </div>
      </main>
    </div>
  );
}
