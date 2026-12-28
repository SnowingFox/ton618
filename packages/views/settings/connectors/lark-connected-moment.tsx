import * as React from "react";
import { ArrowRight, Check, MessageSquare } from "lucide-react";
import type { CaptainAvatar as CaptainAvatarValue, LarkDomain } from "@ton618/core";
import {
  DialogDescription,
  DialogTitle,
  LarkLogo,
  buttonVariants,
  cn,
} from "@ton618/ui";
import { CaptainAvatar } from "../../captains/captain-avatar";
import { larkBotChatUrl, larkRegionLabel } from "./lark-integration-model";

export interface ConnectedMomentProps {
  botName: string;
  captainName: string;
  captainId?: string;
  captainAvatar?: CaptainAvatarValue;
  region?: LarkDomain;
  description?: string;
  /** True inside a Dialog (renders DialogTitle + DialogDescription); false inline in a pane. */
  asDialog?: boolean;
  className?: string;
}

/**
 * Restrained Capy-style Feishu/Lark connected state (TON-602):
 * paired brand tile + hairline connected check + Captain avatar, calm typography,
 * and a flat summary well showing which Feishu/Lark bot links to which captain.
 */
export function ConnectedMoment({
  botName,
  captainName,
  captainId,
  captainAvatar,
  region = "feishu",
  description = "DM it, or @mention it in a group.",
  asDialog = true,
  className,
}: ConnectedMomentProps): React.JSX.Element {
  const cloud = larkRegionLabel(region);
  const titleText = `Connected to ${captainName}`;

  return (
    <div
      role={asDialog ? undefined : "status"}
      data-slot="lark-connected"
      className={cn("flex flex-col items-center gap-4 text-center", className)}
    >
      {/* Paired emblem: Feishu/Lark tile — (✓) — Captain avatar */}
      <div
        data-slot="lark-connected-emblem"
        className="flex items-center justify-center"
      >
        <span className="grid size-10 shrink-0 place-items-center rounded-[10px] border-[0.5px] border-border-2 bg-card">
          <LarkLogo size={20} />
        </span>
        <span className="flex items-center" aria-hidden="true">
          <span className="h-[0.5px] w-5 bg-border-2" />
          <span className="grid size-[18px] place-items-center rounded-full border-[0.5px] border-success/35 bg-success/15 text-success">
            <Check className="size-2.5 stroke-[2.5]" />
          </span>
          <span className="h-[0.5px] w-5 bg-border-2" />
        </span>
        <span className="grid size-10 shrink-0 place-items-center overflow-hidden rounded-[10px] border-[0.5px] border-border-2 bg-card">
          <CaptainAvatar
            avatar={captainAvatar}
            name={captainName}
            seed={captainId || captainName}
            size={38}
            className="rounded-[9px]"
          />
        </span>
      </div>

      <div className="flex min-w-0 max-w-full flex-col gap-1">
        {asDialog ? (
          <DialogTitle className="truncate text-[15px] leading-snug font-medium tracking-[-0.015em] text-foreground">
            {titleText}
          </DialogTitle>
        ) : (
          <p className="truncate text-[15px] leading-snug font-medium tracking-[-0.015em] text-foreground">
            {titleText}
          </p>
        )}
        {asDialog ? (
          <DialogDescription className="text-[12.5px] leading-[18px] text-muted-foreground-2">
            {description}
          </DialogDescription>
        ) : (
          <p className="text-[12.5px] leading-[18px] text-muted-foreground-2">
            {description}
          </p>
        )}
      </div>

      {/* Compact flat summary well (bg-section, no edge) */}
      <div
        data-slot="lark-connected-summary"
        className="inline-flex max-w-full items-center gap-1.5 rounded-lg bg-section px-3 py-1.5 text-caption text-muted-foreground-1"
      >
        <LarkLogo size={13} className="shrink-0" />
        <span className="truncate font-medium text-foreground">{botName}</span>
        <span className="shrink-0 text-muted-foreground-3">· {cloud}</span>
        <ArrowRight className="size-3 shrink-0 text-muted-foreground-3" aria-hidden="true" />
        <span className="truncate font-medium text-foreground">{captainName}</span>
      </div>
    </div>
  );
}

/** Deep link into the Feishu/Lark bot chat. Defaults to primary CTA hierarchy. */
export function ChatLink({
  region,
  appId,
  onOpen,
  size = "sm",
  variant = "primary",
  className,
}: {
  region: LarkDomain;
  appId: string;
  onOpen?: () => void;
  size?: "sm" | "xs";
  variant?: "primary" | "outline";
  className?: string;
}): React.JSX.Element | null {
  if (!appId) return null;
  return (
    <a
      href={larkBotChatUrl(region, appId)}
      target="_blank"
      rel="noreferrer"
      onClick={onOpen}
      data-slot="lark-open-chat"
      className={cn(buttonVariants({ variant, size }), className)}
    >
      <MessageSquare className="size-3.5" aria-hidden="true" />
      Open chat in {larkRegionLabel(region)}
    </a>
  );
}
