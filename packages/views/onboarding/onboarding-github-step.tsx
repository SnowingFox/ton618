import * as React from "react";
import {
  Check,
  Download,
  ExternalLink,
  FolderGit2,
  GitPullRequest,
  Monitor,
  Moon,
  ShieldCheck,
  Sun,
  X,
} from "lucide-react";
import type { CodeProvider, ThemeMode } from "@ton618/core";
import {
  GitHubLogo,
  IconTile,
  Input,
  Pill,
  Pressable,
  SegmentedControl,
  SegmentedControlItem,
  SetupState,
  Skeleton,
  Switch,
  buttonVariants,
} from "@ton618/ui";
import { Disclosure, OtherWayRow } from "../common/disclosure";
import { AppLink } from "../navigation";
import { StepHeader } from "./bare-route-chrome";
import { ONBOARDING_GROUP_CLASS } from "./onboarding-model";

export interface OnboardingGitHubStepProps {
  /** The Git host of this server. null: there is none to connect. undefined: not known yet. */
  codeProvider: CodeProvider | null | undefined;
  githubConnected: boolean;
  githubAvailable: boolean;
  githubLogin?: string;
  githubConnectHref: string;
  githubConnecting: boolean;
  isGithubExternalInstall: boolean;
  onStartGitHubConnect: (e: React.MouseEvent<HTMLAnchorElement>) => void;
  themeMode: ThemeMode;
  onThemeModeChange: (mode: ThemeMode) => void;
  bgEffect: "none" | "grain";
  onBgEffectChange: (effect: "none" | "grain") => void;
  workspaceKind: "personal" | "team";
  inviteInput: string;
  onInviteInputChange: (val: string) => void;
  onCommitInviteTokens: (raw: string) => void;
  inviteEmails: string[];
  onRemoveInviteEmail: (email: string) => void;
  isDesktop: boolean;
  os: string;
  relayOnline: boolean;
  desktopDownloadUrl?: string;
}

export function OnboardingGitHubStep({
  codeProvider,
  githubConnected,
  githubAvailable,
  githubLogin,
  githubConnectHref,
  githubConnecting,
  isGithubExternalInstall,
  onStartGitHubConnect,
  themeMode,
  onThemeModeChange,
  bgEffect,
  onBgEffectChange,
  workspaceKind,
  inviteInput,
  onInviteInputChange,
  onCommitInviteTokens,
  inviteEmails,
  onRemoveInviteEmail,
  isDesktop,
  os,
  relayOnline,
  desktopDownloadUrl,
}: OnboardingGitHubStepProps): React.JSX.Element {
  return (
    <div className="flex flex-col gap-5">
      <StepHeader
        title={codeProvider ? `Connect ${codeProvider.name} & essentials` : codeProvider === null ? "Essentials" : <Skeleton className="h-7 w-64 max-w-full" />}
        description={codeProvider !== null ? "Give cloud agents scoped repository access and tune your workspace defaults." : "Tune your workspace defaults."}
      />

      {/* The Git host of this server */}
      {codeProvider === undefined && <Skeleton className="h-[158px] w-full rounded-[var(--radius-card)]" />}
      {codeProvider && (
        <div className={ONBOARDING_GROUP_CLASS}>
          <div className="flex items-center justify-between gap-3 px-4 py-3">
            <div className="flex min-w-0 items-center gap-3">
              <IconTile>
                {codeProvider.id === "github" ? <GitHubLogo /> : <FolderGit2 />}
              </IconTile>
              <div className="flex min-w-0 flex-col gap-0.5">
                <span className="text-label font-medium text-foreground">{codeProvider.name}</span>
                <span className="truncate text-caption text-muted-foreground-2">
                  Repository access for cloud agents
                </span>
              </div>
            </div>
            {codeProvider.id !== "github" ? (
              <ConnectHost provider={codeProvider} />
            ) : githubConnected ? (
              <Pill tone="success">
                <Check />
                <span>Connected · @{githubLogin}</span>
              </Pill>
            ) : githubAvailable ? (
              <a
                href={githubConnectHref}
                onClick={onStartGitHubConnect}
                aria-busy={githubConnecting || undefined}
                target={isGithubExternalInstall ? "_blank" : undefined}
                rel={isGithubExternalInstall ? "noreferrer" : undefined}
                className={buttonVariants({ variant: "outline", size: "sm" })}
              >
                <GitHubLogo className="size-3.5" />
                <span>Connect GitHub</span>
                {isGithubExternalInstall && <ExternalLink className="size-3" />}
              </a>
            ) : (
              <Pill tone="neutral">Not configured</Pill>
            )}
          </div>

          <ul className="flex flex-col gap-2 bg-section px-4 py-3">
            <li className="flex items-center gap-2.5 text-caption text-muted-foreground-1">
              <FolderGit2 className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span>Only the repositories you pick</span>
            </li>
            <li className="flex items-center gap-2.5 text-caption text-muted-foreground-1">
              <GitPullRequest className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span>Changes arrive as pull requests</span>
            </li>
            <li className="flex items-center gap-2.5 text-caption text-muted-foreground-1">
              <ShieldCheck className="size-3.5 shrink-0 text-muted-foreground-2" />
              <span>No token on the machine</span>
            </li>
          </ul>
        </div>
      )}

      {/* Recommended controls */}
      <div className={ONBOARDING_GROUP_CLASS}>
        {/* Theme */}
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">Theme</span>
            <span className="text-caption text-muted-foreground-2">
              Applied live to this workspace
            </span>
          </div>
          <SegmentedControl aria-label="Theme">
            {(
              [
                { id: "light" as ThemeMode, label: "Light", icon: Sun },
                { id: "dark" as ThemeMode, label: "Dark", icon: Moon },
                { id: "system" as ThemeMode, label: "System", icon: Monitor },
              ] as const
            ).map((opt) => {
              const Icon = opt.icon;
              return (
                <SegmentedControlItem
                  key={opt.id}
                  active={themeMode === opt.id}
                  onClick={() => onThemeModeChange(opt.id)}
                  className="px-2"
                >
                  <Icon className="size-3" />
                  <span>{opt.label}</span>
                </SegmentedControlItem>
              );
            })}
          </SegmentedControl>
        </div>

        {/* Surface grain */}
        <div className="flex items-center justify-between gap-4 px-4 py-3">
          <div className="flex min-w-0 flex-col gap-0.5">
            <span className="text-label font-medium text-foreground">Paper grain</span>
            <span className="text-caption text-muted-foreground-2">
              A subtle film texture over the workspace
            </span>
          </div>
          <Switch
            size="sm"
            checked={bgEffect === "grain"}
            onCheckedChange={(checked) => onBgEffectChange(checked ? "grain" : "none")}
          />
        </div>

        {/* Invite teammates (team workspaces) */}
        {workspaceKind === "team" && (
          <div className="flex flex-col gap-2.5 px-4 py-3">
            <div className="flex flex-col gap-0.5">
              <span className="text-label font-medium text-foreground">Invite teammates</span>
              <span className="text-caption text-muted-foreground-2">
                Press Enter or comma to add emails. Invites go out when setup finishes.
              </span>
            </div>
            <Input
              type="text"
              value={inviteInput}
              data-onboarding-enter="ignore"
              onChange={(e) => {
                const val = e.target.value;
                if (val.includes(",")) {
                  onCommitInviteTokens(val);
                } else {
                  onInviteInputChange(val);
                }
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === ",") {
                  e.preventDefault();
                  onCommitInviteTokens(inviteInput);
                }
              }}
              onBlur={() => {
                if (inviteInput.trim()) onCommitInviteTokens(inviteInput);
              }}
              placeholder="alex@acme.dev, sam@acme.dev"
            />
            {inviteEmails.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {inviteEmails.map((em) => (
                  <Pill key={em} tone="neutral" className="pr-1 text-foreground">
                    <span>{em}</span>
                    <Pressable
                      type="button"
                      aria-label={`Remove ${em}`}
                      onClick={() => onRemoveInviteEmail(em)}
                      className="flex size-3.5 cursor-pointer items-center justify-center rounded-full text-muted-foreground-2 transition-colors hover:bg-secondary-hover hover:text-foreground"
                    >
                      <X className="size-2.5" />
                    </Pressable>
                  </Pill>
                ))}
              </div>
            )}
          </div>
        )}

        {/* Desktop app status (on the web it is optional: under Other ways below) */}
        {isDesktop && (
          <div className="flex items-center justify-between gap-4 px-4 py-3">
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="text-label font-medium text-foreground">
                {os === "macos" ? "This Mac" : "This computer"}
              </span>
              <SetupState
                size="micro"
                state={relayOnline ? "connected" : "found"}
                label={relayOnline ? "Added" : "Not added yet"}
                detail={relayOnline ? "threads can run here" : undefined}
              />
            </div>
          </div>
        )}
      </div>

      {!isDesktop && (
        <Disclosure label="Other ways">
          <OtherWayRow
            title="Desktop app"
            detail="Optional: run threads on your own computer and relay your Magpie."
            action={
              <a
                href={desktopDownloadUrl}
                target="_blank"
                rel="noreferrer"
                className={buttonVariants({ variant: "outline", size: "xs" })}
              >
                <Download className="size-3" />
                <span>Download</span>
              </a>
            }
          />
        </Disclosure>
      )}
    </div>
  );
}

/** Connects a Git host that isn't GitHub on its own page of the settings. */
function ConnectHost({ provider }: { provider: CodeProvider }): React.JSX.Element | null {
  if (!provider.status) return <Skeleton className="h-7 w-28" />;
  if (provider.status === "connected") {
    return (
      <Pill tone="success">
        <Check />
        <span>{["Connected", provider.account].filter(Boolean).join(" · ")}</span>
      </Pill>
    );
  }
  return (
    <AppLink to={provider.connect.page} className={buttonVariants({ variant: "outline", size: "sm" })}>
      {provider.connect.label}
    </AppLink>
  );
}
