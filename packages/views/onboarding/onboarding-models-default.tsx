import * as React from "react";
import { ChevronDown, Download, KeyRound, RefreshCw } from "lucide-react";
import {
  Button,
  ClaudeCodeLogo,
  CodexLogo,
  DotGridLoader,
  IconTile,
  Input,
  Label,
  MagpieLogo,
  Pressable,
  ProviderLogo,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SetupRow,
  Skeleton,
  buttonVariants,
  cn,
} from "@ton618/ui";
import { Disclosure, OtherWayRow } from "../common/disclosure";
import { ComputerConnection } from "../settings/models/computer-sign-in";
import { openMagpieGuide } from "../setup/use-setup-state";
import { StepHeader } from "./bare-route-chrome";
import { MagpieOnboardingRow } from "./magpie-onboarding-row";
import {
  BYOK_OPTIONS,
  ONBOARDING_GROUP_CLASS,
  type LocalAuthProbeState,
} from "./onboarding-model";
import type { OnboardingSourceRow } from "./onboarding-sources-model";

export interface OnboardingModelsStepProps {
  isDesktop: boolean;
  os: string;
  hasLocalProbe: boolean;
  hasDesktopAuth: boolean;
  desktopDownloadUrl?: string;
  magpieFound: boolean;
  probeState: LocalAuthProbeState;
  desktopSources: OnboardingSourceRow[];
  onRescan: () => void;
  onConnectSource: (id: "claude" | "codex", name: string) => void;
  onEnrollRelay: () => void;
  byokOpen: boolean;
  onToggleByok: () => void;
  byokPresetId: string;
  onByokPresetChange: (presetId: string) => void;
  byokScope: "personal" | "workspace";
  onByokScopeChange: (scope: "personal" | "workspace") => void;
  byokApiKey: string;
  onByokApiKeyChange: (key: string) => void;
  savedByokLabels: string[];
  savingByok: boolean;
  onSaveByok: (e: React.FormEvent) => void;
  /** Advance to the next onboarding step (available to custom registered panels). */
  onNext?: () => void;
}

const WEB_SUBSCRIPTION_ROWS = [
  {
    id: "claude" as const,
    name: "Claude Code",
    subtitle: "Claude Pro / Max subscription",
    logo: <ClaudeCodeLogo mono className="size-4 text-foreground" />,
  },
  {
    id: "codex" as const,
    name: "ChatGPT",
    subtitle: "Codex on your computer",
    logo: <CodexLogo className="size-4 text-foreground" />,
  },
  {
    id: "grok" as const,
    name: "Grok",
    subtitle: "SuperGrok or X Premium with OpenCode",
    logo: <ProviderLogo provider="xai" size={16} mono />,
  },
];

/** Default Models onboarding section: step header, Magpie & subscription relays, and Other ways. */
export function OnboardingModelsSubscriptionsPanel({
  isDesktop,
  os,
  hasLocalProbe,
  hasDesktopAuth,
  desktopDownloadUrl,
  magpieFound,
  probeState,
  desktopSources,
  onRescan,
  onConnectSource,
  onEnrollRelay,
}: OnboardingModelsStepProps): React.JSX.Element {
  return (
    <>
      <StepHeader
        title="Bring a model subscription"
        description="Use plans you already pay for. Magpie relays them from your device; nothing is billed by us."
        action={
          isDesktop && hasLocalProbe ? (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              disabled={probeState.loading}
              onClick={onRescan}
              className="text-muted-foreground-1"
            >
              <RefreshCw className="size-3.5" />
              <span>Rescan</span>
            </Button>
          ) : undefined
        }
      />

      {/* Subscription & local relay list. Magpie leads (owner, TON-196): one local relay for
          every plan; Claude Code and Codex follow, unchanged. */}
      <div className={ONBOARDING_GROUP_CLASS}>
        <MagpieOnboardingRow found={magpieFound} onSetUp={() => openMagpieGuide()} />
        {probeState.loading
          ? [0, 1].map((idx) => (
              <div
                key={idx}
                aria-hidden="true"
                className="flex items-center justify-between gap-3 px-4 py-3"
              >
                <div className="flex items-center gap-3">
                  <Skeleton className="size-8 rounded-md" />
                  <div className="flex flex-col gap-0.5">
                    <div className="flex h-[18px] items-center">
                      <Skeleton className="h-3.5 w-28 rounded-[3px]" />
                    </div>
                    <div className="flex h-4 items-center">
                      <Skeleton className="h-3 w-44 rounded-[3px]" />
                    </div>
                  </div>
                </div>
                <Skeleton className="h-5 w-20 rounded-full" />
              </div>
            ))
          : isDesktop
            ? desktopSources
                .filter((row) => row.id !== "magpie")
                .map((row) => (
                  <SetupRow
                    key={row.id}
                    icon={
                      row.id === "magpie" ? (
                        <MagpieLogo className="size-4 text-foreground" />
                      ) : row.id === "claude" ? (
                        <ClaudeCodeLogo mono className="size-4 text-foreground" />
                      ) : (
                        <CodexLogo className="size-4 text-foreground" />
                      )
                    }
                    title={row.name}
                    state={row.state}
                    stateLabel={row.label}
                    stateDetail={row.detail}
                    action={
                      row.action === "connect" ? (
                        <Button
                          variant="outline"
                          type="button"
                          size="xs"
                          onClick={() =>
                            onConnectSource(row.id as "claude" | "codex", row.name)
                          }
                        >
                          Connect
                        </Button>
                      ) : row.action === "add_computer" ? (
                        <Button
                          type="button"
                          variant="outline"
                          size="xs"
                          disabled={probeState.enrollingRelay || !hasDesktopAuth}
                          onClick={onEnrollRelay}
                        >
                          {probeState.enrollingRelay ? (
                            <DotGridLoader size={10} label="Adding" />
                          ) : null}
                          <span>{os === "macos" ? "Add this Mac" : "Add this computer"}</span>
                        </Button>
                      ) : null
                    }
                  />
                ))
            : WEB_SUBSCRIPTION_ROWS.map((row) => (
                <div key={row.id} className="flex flex-col">
                  <div className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <IconTile>{row.logo}</IconTile>
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <span className="truncate text-label font-medium text-foreground">
                          {row.name}
                        </span>
                        <span className="line-clamp-2 text-caption text-muted-foreground-2 sm:line-clamp-1">
                          {row.subtitle}
                        </span>
                      </div>
                    </div>
                  </div>
                  <div className="px-4 pb-3.5 pl-[60px]">
                    {row.id !== "claude" ? (
                      <ComputerConnection provider={row.id === "codex" ? "chatgpt" : "grok"} />
                    ) : (
                      <p className="text-[12px] text-muted-foreground-2">
                        Run <code>claude auth login</code> on your computer, then connect Claude Code in Settings → Models.
                      </p>
                    )}
                  </div>
                </div>
              ))}
      </div>

      {!isDesktop && (
        <Disclosure label="Other ways">
          <div className="flex flex-col divide-y divide-border-1">
            <OtherWayRow
              title="Use CLI logins from your computer"
              detail={
                <>
                  Sign in with <code className="font-mono">claude auth login</code> or{" "}
                  <code className="font-mono">codex login</code>, then connect TON 618
                  Desktop to relay them. They stay on your machine.
                </>
              }
              action={
                <a
                  href={desktopDownloadUrl}
                  target="_blank"
                  rel="noreferrer"
                  className={buttonVariants({ variant: "outline", size: "xs" })}
                >
                  <Download className="size-3" />
                  <span>Get Desktop</span>
                </a>
              }
            />
          </div>
        </Disclosure>
      )}
    </>
  );
}

/** Inline quick-expand BYOK card for the Models onboarding step. */
export function OnboardingByokCard({
  byokOpen,
  onToggleByok,
  byokPresetId,
  onByokPresetChange,
  byokScope,
  onByokScopeChange,
  byokApiKey,
  onByokApiKeyChange,
  savedByokLabels,
  savingByok,
  onSaveByok,
}: OnboardingModelsStepProps): React.JSX.Element {
  return (
    <div className={ONBOARDING_GROUP_CLASS}>
      <Pressable
        type="button"
        aria-expanded={byokOpen}
        onClick={onToggleByok}
        className="flex w-full cursor-pointer items-center justify-between gap-3 px-4 py-3 text-left transition-colors outline-none hover:bg-secondary/35 focus-visible:bg-secondary/35 focus-visible:ring-0"
      >
        <div className="flex min-w-0 items-center gap-3">
          <IconTile>
            <KeyRound />
          </IconTile>
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">
              Add an API key (BYOK)
            </span>
            <span className="line-clamp-2 text-caption text-muted-foreground-2 sm:truncate">
              {savedByokLabels.length > 0
                ? `Added: ${savedByokLabels.join(", ")}`
                : "Anthropic, OpenAI, OpenRouter, Gemini or DeepSeek"}
            </span>
          </div>
        </div>
        <ChevronDown
          className={cn(
            "size-4 shrink-0 text-muted-foreground-2 transition-transform duration-200",
            byokOpen && "rotate-180",
          )}
        />
      </Pressable>

      {byokOpen && (
        <form onSubmit={onSaveByok} className="flex flex-col gap-3 bg-section px-4 py-3.5">
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ob-byok-provider" className="text-caption text-muted-foreground-1">
                Provider
              </Label>
              <Select
                value={byokPresetId}
                onValueChange={(v) => {
                  if (v) onByokPresetChange(v);
                }}
              >
                <SelectTrigger id="ob-byok-provider" className="w-full">
                  <SelectValue>
                    {BYOK_OPTIONS.find((p) => p.id === byokPresetId)?.label}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  {BYOK_OPTIONS.map((opt) => (
                    <SelectItem key={opt.id} value={opt.id}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <div className="flex flex-col gap-1.5">
              <Label htmlFor="ob-byok-scope" className="text-caption text-muted-foreground-1">
                Scope
              </Label>
              <Select
                value={byokScope}
                onValueChange={(v) => {
                  if (v === "personal" || v === "workspace") onByokScopeChange(v);
                }}
              >
                <SelectTrigger id="ob-byok-scope" className="w-full">
                  <SelectValue>
                    {byokScope === "personal" ? "Personal only" : "Share with workspace"}
                  </SelectValue>
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="personal">Personal only</SelectItem>
                  <SelectItem value="workspace">Share with workspace</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>

          <div className="flex flex-col gap-1.5">
            <Label htmlFor="ob-byok-key" className="text-caption text-muted-foreground-1">
              API key
            </Label>
            <div className="flex gap-2">
              <Input
                id="ob-byok-key"
                type="password"
                value={byokApiKey}
                onChange={(e) => onByokApiKeyChange(e.target.value)}
                placeholder={
                  BYOK_OPTIONS.find((p) => p.id === byokPresetId)?.placeholder ?? "sk-…"
                }
                data-onboarding-enter="ignore"
                className="font-mono"
              />
              <Button
                type="submit"
                variant="outline"
                disabled={savingByok || !byokApiKey.trim()}
              >
                {savingByok ? "Saving…" : "Save key"}
              </Button>
            </div>
          </div>
        </form>
      )}
    </div>
  );
}

/** Placeholder rendered while a registered Models panel's `useShown` hook is still loading. */
export function OnboardingModelPanelSkeleton(): React.JSX.Element {
  return (
    <div aria-hidden="true" data-slot="onboarding-model-panel-skeleton" className="flex flex-col gap-5">
      <div className="flex flex-col gap-1.5">
        <Skeleton className="h-5 w-44 rounded-[4px]" />
        <Skeleton className="h-3.5 w-72 max-w-full rounded-[3px]" />
      </div>
      <div className={ONBOARDING_GROUP_CLASS}>
        {[0, 1].map((idx) => (
          <div key={idx} className="flex items-center justify-between gap-3 px-4 py-3">
            <div className="flex items-center gap-3">
              <Skeleton className="size-8 rounded-md" />
              <div className="flex flex-col gap-1">
                <Skeleton className="h-3.5 w-28 rounded-[3px]" />
                <Skeleton className="h-3 w-44 rounded-[3px]" />
              </div>
            </div>
            <Skeleton className="h-6 w-20 rounded-[4px]" />
          </div>
        ))}
      </div>
    </div>
  );
}
