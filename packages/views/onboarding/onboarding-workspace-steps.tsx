import * as React from "react";
import { User, Users } from "lucide-react";
import { IconTile, Input, Label, OptionCard, SelectionIndicator } from "@ton618/ui";
import { StepHeader } from "./bare-route-chrome";
import { getInitials } from "./onboarding-model";

export interface OnboardingWorkspaceStepProps {
  workspaceKind: "personal" | "team";
  onWorkspaceKindChange: (kind: "personal" | "team") => void;
  workspaceName: string;
  onWorkspaceNameChange: (name: string) => void;
  defaultThreadVisibility: "workspace" | "private";
  onDefaultThreadVisibilityChange: (visibility: "workspace" | "private") => void;
}

export function OnboardingWorkspaceStep({
  workspaceKind,
  onWorkspaceKindChange,
  workspaceName,
  onWorkspaceNameChange,
  defaultThreadVisibility,
  onDefaultThreadVisibilityChange,
}: OnboardingWorkspaceStepProps): React.JSX.Element {
  return (
    <div className="flex flex-col gap-5">
      <StepHeader
        title="Who is this workspace for?"
        description="You can invite people later either way."
      />

      <div
        role="radiogroup"
        aria-label="Workspace kind"
        className="grid grid-cols-1 gap-3 sm:grid-cols-2"
      >
        {(
          [
            {
              id: "personal" as const,
              label: "Just me",
              desc: "Your repos, your plan",
              Icon: User,
            },
            {
              id: "team" as const,
              label: "My team",
              desc: "Shared threads, Cloud and reviews",
              Icon: Users,
            },
          ] as const
        ).map((opt) => {
          const active = workspaceKind === opt.id;
          return (
            <OptionCard
              key={opt.id}
              selected={active}
              onClick={() => onWorkspaceKindChange(opt.id)}
              className="flex flex-col gap-4 p-4"
            >
              <div className="flex items-start justify-between">
                <IconTile>
                  <opt.Icon />
                </IconTile>
                <SelectionIndicator checked={active} />
              </div>
              <div className="flex flex-col gap-0.5">
                <span className="text-label font-medium text-foreground">{opt.label}</span>
                <span className="text-caption text-muted-foreground-2">{opt.desc}</span>
              </div>
            </OptionCard>
          );
        })}
      </div>

      {workspaceKind === "team" && (
        <div className="flex flex-col gap-4 border-t-[0.5px] border-border-1 pt-5">
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="ob-ws-name" className="text-caption text-muted-foreground-1">
              Workspace name
            </Label>
            <Input
              id="ob-ws-name"
              value={workspaceName}
              onChange={(e) => onWorkspaceNameChange(e.target.value)}
              placeholder="Acme Engineering"
              autoFocus
            />
          </div>

          <div className="flex flex-col gap-1.5">
            <span className="text-caption text-muted-foreground-1">
              Default thread visibility
            </span>
            <div
              role="radiogroup"
              aria-label="Default thread visibility"
              className="grid grid-cols-1 gap-2 sm:grid-cols-2"
            >
              {(
                [
                  {
                    id: "workspace" as const,
                    label: "Everyone in workspace",
                    desc: "Shared by default",
                  },
                  {
                    id: "private" as const,
                    label: "Private by default",
                    desc: "Only visible to creator",
                  },
                ] as const
              ).map((opt) => {
                const active = defaultThreadVisibility === opt.id;
                return (
                  <OptionCard
                    key={opt.id}
                    selected={active}
                    onClick={() => onDefaultThreadVisibilityChange(opt.id)}
                    className="flex items-center justify-between gap-3 px-3 py-2.5"
                  >
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="text-caption font-medium text-foreground">
                        {opt.label}
                      </span>
                      <span className="text-micro text-muted-foreground-2">{opt.desc}</span>
                    </div>
                    <SelectionIndicator checked={active} />
                  </OptionCard>
                );
              })}
            </div>
            <p className="text-micro text-muted-foreground-2">
              Private threads are hidden even from workspace admins.
            </p>
          </div>
        </div>
      )}
    </div>
  );
}

export interface OnboardingProfileStepProps {
  avatarUrl?: string;
  email?: string;
  githubLogin?: string;
  displayName: string;
  onDisplayNameChange: (name: string) => void;
  workspaceKind: "personal" | "team";
  workspaceName: string;
  onWorkspaceNameChange: (name: string) => void;
}

export function OnboardingProfileStep({
  avatarUrl,
  email,
  githubLogin,
  displayName,
  onDisplayNameChange,
  workspaceKind,
  workspaceName,
  onWorkspaceNameChange,
}: OnboardingProfileStepProps): React.JSX.Element {
  const [failedAvatarUrl, setFailedAvatarUrl] = React.useState<string | null>(null);
  return (
    <div className="flex flex-col gap-5">
      <StepHeader
        title="What should we call you?"
        description="Used on shared threads, commits, and workspace invitations."
      />

      <div className="flex items-center gap-3.5 rounded-[var(--radius-card)] bg-section px-4 py-3.5">
        {avatarUrl && failedAvatarUrl !== avatarUrl ? (
          <img
            src={avatarUrl}
            alt=""
            referrerPolicy="no-referrer"
            onError={() => setFailedAvatarUrl(avatarUrl)}
            className="size-11 shrink-0 rounded-full object-cover ring-[0.5px] ring-border-2"
          />
        ) : (
          <div className="flex size-11 shrink-0 items-center justify-center rounded-full bg-card text-label font-semibold text-foreground shadow-plate ring-[0.5px] ring-border-2">
            {getInitials(displayName, email)}
          </div>
        )}
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-label font-medium text-foreground">
            {displayName.trim() || "Your name"}
          </span>
          <span className="truncate text-caption text-muted-foreground-2">
            {email || (githubLogin ? `@${githubLogin}` : "Workspace member")}
          </span>
        </div>
      </div>

      <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="ob-display-name" className="text-caption text-muted-foreground-1">
            Your name
          </Label>
          <Input
            id="ob-display-name"
            value={displayName}
            onChange={(e) => onDisplayNameChange(e.target.value)}
            placeholder="Ada Lovelace"
            autoFocus
          />
        </div>

        {workspaceKind === "personal" && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="ob-personal-ws" className="text-caption text-muted-foreground-1">
              Workspace name <span className="text-muted-foreground-3">(optional)</span>
            </Label>
            <Input
              id="ob-personal-ws"
              value={workspaceName}
              onChange={(e) => onWorkspaceNameChange(e.target.value)}
              placeholder="Personal Workspace"
            />
          </div>
        )}
      </div>
    </div>
  );
}
