import * as React from "react";
import { Building2 } from "lucide-react";
import { useNavigate } from "react-router-dom";
import {
  useAcceptInviteLink,
  useAuthMe,
  useInviteLinkInfo,
  useSwitchWorkspace,
  type InviteLinkInfo,
} from "@galaxia/core";
import { Button, DotGridLoader, PixelIllustration, Skeleton, cn } from "@galaxia/ui";
import { PersonAvatar } from "../automations/person-avatar";
import { decisionPrimary } from "../outcomes/decision-primary";
import { SuccessCheck } from "../settings/connectors/lark-qr-setup";
import { BARE_PANEL_CLASS, BareRouteBackdrop, BareRouteTopBar } from "./bare-route-chrome";
import {
  captureInviteToken,
  clearStoredInviteToken,
  inviteLine,
  inviteLinkErrorView,
  inviteLinkView,
  memberCountText,
  type InviteLinkView,
} from "./invite-link-model";

/**
 * /invite#<token> (TON-197): one centered card. The workspace, who invited you and the role,
 * then Decline / Accept. Signed-out visitors were sent through sign-in by the AuthGate and land
 * back here; the token waited in this tab's sessionStorage (invite-link-model.ts).
 */
export function InviteLinkPage(): React.JSX.Element {
  const navigate = useNavigate();
  const me = useAuthMe();
  const [token] = React.useState(() => captureInviteToken());
  const lookup = useInviteLinkInfo(token);
  const accept = useAcceptInviteLink();
  const switchWorkspace = useSwitchWorkspace();
  const [acceptError, setAcceptError] = React.useState<InviteLinkView>();

  const view: InviteLinkView | undefined =
    acceptError ?? inviteLinkView({ token, info: lookup.data, error: lookup.error, accepted: accept.data });

  const leave = (to: string) => {
    clearStoredInviteToken();
    navigate(to, { replace: true });
  };
  const home = me.data?.onboardedAt ? "/new" : "/onboarding";

  const onAccept = () => {
    if (!token) return;
    setAcceptError(undefined);
    accept.mutate(token, {
      onSuccess: () => clearStoredInviteToken(),
      onError: (err) => setAcceptError(inviteLinkErrorView(err as Error & { code?: string; status?: number })),
    });
  };

  return (
    <div className="relative flex min-h-dvh w-full flex-col overflow-hidden bg-bg text-foreground">
      <BareRouteBackdrop />
      <BareRouteTopBar />
      <main className="relative z-10 flex flex-1 flex-col items-center justify-center px-3 pt-2 pb-16 sm:px-4">
        <div
          data-slot="invite-link"
          data-state={view?.kind ?? "loading"}
          className={cn(BARE_PANEL_CLASS, "max-w-[400px] gap-6 px-6 pt-7 pb-6 sm:px-7")}
        >
          {!view ? (
            <InviteSkeleton />
          ) : (
            <InviteBody
              view={view}
              accepting={accept.isPending}
              onAccept={onAccept}
              onDecline={() => leave(home)}
              onOpen={() => {
                // Already a member (seen on lookup): move there, as accepting would have.
                const wsId = view?.kind === "member" && !accept.data ? view.info.workspaceId : undefined;
                if (!wsId) return leave(home);
                switchWorkspace.mutate(wsId, { onSettled: () => leave(home) });
              }}
              onHome={() => leave(home)}
            />
          )}
        </div>
      </main>
    </div>
  );
}

/** Same footprint as the invite state: tile, two lines, a meta line, two buttons. */
function InviteSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-5" aria-hidden="true">
      <Skeleton className="size-12 rounded-lg" />
      <div className="flex w-full flex-col items-center gap-2">
        <Skeleton className="h-6 w-48 rounded-[4px]" />
        <Skeleton className="h-4 w-64 rounded-[3px]" />
      </div>
      <Skeleton className="h-4 w-40 rounded-[3px]" />
      <div className="flex w-full gap-2">
        <Skeleton className="h-[var(--button-height-default)] flex-1" />
        <Skeleton className="h-[var(--button-height-default)] flex-1" />
      </div>
    </div>
  );
}

/** The workspace's tile: a neutral building glyph (no letter tiles, no colour blocks). */
function WorkspaceTile(): React.JSX.Element {
  return (
    <span
      aria-hidden="true"
      className="grid size-12 place-items-center rounded-lg bg-secondary text-muted-foreground-1 ring-[0.5px] ring-border-2"
    >
      <Building2 className="size-5" strokeWidth={1.75} />
    </span>
  );
}

function Heading({ title, children }: { title: string; children?: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-1.5 text-center">
      <h1 className="text-title-sm font-semibold tracking-[-0.015em] text-balance text-foreground">{title}</h1>
      {children && <p className="max-w-[320px] text-caption text-muted-foreground-2">{children}</p>}
    </div>
  );
}

/** "Ada · 3 members": the inviter's face and the team's size, one muted line. */
function MetaLine({ info }: { info: InviteLinkInfo }): React.JSX.Element {
  return (
    <div className="flex items-center justify-center gap-1.5 text-caption text-muted-foreground-2">
      {info.invitedByName && (
        <>
          <PersonAvatar url={info.invitedByAvatarUrl} size={16} />
          <span className="max-w-[160px] truncate">{info.invitedByName}</span>
          <span aria-hidden="true">·</span>
        </>
      )}
      <span className="tabular-nums">{memberCountText(info.memberCount)}</span>
    </div>
  );
}

function Outcome({
  art,
  title,
  children,
  action,
  onAction,
}: {
  art: React.ReactNode;
  title: string;
  children?: React.ReactNode;
  action: string;
  onAction: () => void;
}): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-5">
      {art}
      <Heading title={title}>{children}</Heading>
      <Button type="button" variant="outline" className="w-full" onClick={onAction}>
        {action}
      </Button>
    </div>
  );
}

function InviteBody({
  view,
  accepting,
  onAccept,
  onDecline,
  onOpen,
  onHome,
}: {
  view: InviteLinkView;
  accepting: boolean;
  onAccept: () => void;
  onDecline: () => void;
  onOpen: () => void;
  onHome: () => void;
}): React.JSX.Element {
  const errorArt = <PixelIllustration name="error" cell={3} />;
  switch (view.kind) {
    case "missing":
      return (
        <Outcome art={errorArt} title="This link is incomplete" action="Go to galaxia" onAction={onHome}>
          Open the full invite link you were sent.
        </Outcome>
      );
    case "invalid":
      return (
        <Outcome art={errorArt} title="This invite link doesn't work" action="Go to galaxia" onAction={onHome}>
          It may have been revoked. Ask the person who sent it for a new one.
        </Outcome>
      );
    case "expired":
      return (
        <Outcome art={errorArt} title="This invite link has expired" action="Go to galaxia" onAction={onHome}>
          Ask the person who sent it for a new one.
        </Outcome>
      );
    case "used_up":
      return (
        <Outcome art={errorArt} title="This invite link is used up" action="Go to galaxia" onAction={onHome}>
          It has been used as many times as it allows. Ask for a new one.
        </Outcome>
      );
    case "removed":
      return (
        <Outcome art={errorArt} title="You can't join with this link" action="Go to galaxia" onAction={onHome}>
          {view.message}
        </Outcome>
      );
    case "rate_limited":
    case "error":
      return (
        <Outcome art={errorArt} title="Couldn't open this invite" action="Go to galaxia" onAction={onHome}>
          {view.message}
        </Outcome>
      );
    case "member":
      return (
        <Outcome art={<WorkspaceTile />} title={`You're already in ${view.info.workspaceName}`} action={`Open ${view.info.workspaceName}`} onAction={onOpen} />
      );
    case "joined":
      return (
        <Outcome art={<SuccessCheck size={48} />} title={`You joined ${view.info.workspaceName}`} action={`Open ${view.info.workspaceName}`} onAction={onOpen}>
          You can switch workspaces anytime from the account menu.
        </Outcome>
      );
    case "invite":
      return (
        <div className="flex flex-col items-center gap-5">
          <WorkspaceTile />
          <Heading title={`Join ${view.info.workspaceName}`}>{inviteLine(view.info)}</Heading>
          <MetaLine info={view.info} />
          <div className="flex w-full gap-2">
            <Button type="button" variant="ghost" className="flex-1" disabled={accepting} onClick={onDecline}>
              Decline
            </Button>
            <Button type="button" {...decisionPrimary} className="flex-1" disabled={accepting} onClick={onAccept}>
              {accepting ? <DotGridLoader size={12} label="Joining" /> : null}
              <span>Accept</span>
            </Button>
          </div>
        </div>
      );
  }
}
