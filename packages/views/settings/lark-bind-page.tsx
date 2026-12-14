import * as React from "react";
import { Info, Link2 } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import { useConfirmLarkBind, useLarkBind } from "@ton618/core";
import { Button, DotGridLoader, LarkLogo, PixelIllustration, Skeleton, Ton618Mark, cn } from "@ton618/ui";
import { SuccessCheck } from "./connectors/lark-qr-setup";
import { BARE_PANEL_CLASS, BareRouteBackdrop } from "../onboarding/bare-route-chrome";
import { larkBindBotName, larkBindView, type LarkBindView } from "./lark-bind-model";

/**
 * /lark/bind?token=…: a Feishu/Lark user who messaged a bot before linking their account lands
 * here (after signing in) to confirm which ton618 account their chat identity belongs to. Once
 * confirmed, the message that triggered the link is delivered to the bot.
 *
 * One centered card per state, one primary action. The confirm state shows who asked (the
 * Feishu sender and their message) next to the ton618 account it will run as, plus a gentle
 * note not to confirm a forwarded link: the security rule is that only the person who just
 * messaged the bot should link.
 */
export function LarkBindPage(): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();
  const token = React.useMemo(
    () => new URLSearchParams(location.search).get("token")?.trim() || undefined,
    [location.search],
  );
  const bind = useLarkBind(token);
  const confirm = useConfirmLarkBind(token ?? "");
  const view = larkBindView({
    token,
    info: bind.data,
    error: bind.error,
    confirmed: confirm.data ? { delivered: confirm.data.delivered } : undefined,
  });

  return (
    <main className="relative flex min-h-dvh w-full flex-col items-center justify-center overflow-hidden bg-bg px-3 py-10 text-foreground sm:px-4">
      <BareRouteBackdrop />
      <div data-slot="lark-bind" data-state={view?.kind ?? "loading"} className={cn(BARE_PANEL_CLASS, "relative z-10 max-w-[400px] gap-6 px-6 pt-7 pb-6 sm:px-7")}>
        <div className="flex items-center justify-center gap-2.5" aria-hidden="true">
          <Ton618Mark size={28} />
          <span className="h-px w-5 bg-border-3" />
          <span className="grid size-7 place-items-center rounded-md bg-secondary">
            <LarkLogo size={16} />
          </span>
        </div>
        {!view ? (
          <BindSkeleton />
        ) : (
          <BindBody
            view={view}
            pending={confirm.isPending}
            error={confirm.error?.message}
            onConfirm={() => confirm.mutate()}
            onDone={() => navigate(view.kind === "linked" ? `/bots/${view.info.botId}` : "/new", { replace: true })}
          />
        )}
      </div>
    </main>
  );
}

function BindSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-5" aria-hidden="true">
      <div className="flex w-full flex-col items-center gap-2">
        <Skeleton className="h-6 w-52 rounded-[4px]" />
        <Skeleton className="h-4 w-64 rounded-[3px]" />
      </div>
      <Skeleton className="h-[108px] w-full rounded-[var(--radius-card)]" />
      <Skeleton className="h-[var(--button-height-default)] w-full" />
    </div>
  );
}

/** Centered title + one line, the shape every state shares. */
function Heading({ title, children }: { title: string; children?: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-1.5 text-center">
      <h1 className="text-title-sm font-semibold tracking-[-0.015em] text-foreground">{title}</h1>
      {children && <p className="max-w-[320px] text-caption text-muted-foreground-2">{children}</p>}
    </div>
  );
}

/** A finished or dead link: illustration or check, heading, one button. */
function Outcome({
  art,
  title,
  children,
  action,
  onAction,
  primary = false,
}: {
  art: React.ReactNode;
  title: string;
  children?: React.ReactNode;
  action: string;
  onAction: () => void;
  primary?: boolean;
}): React.JSX.Element {
  return (
    <div className="flex flex-col items-center gap-5">
      {art}
      <Heading title={title}>{children}</Heading>
      <Button type="button" variant={primary ? "default" : "outline"} className="w-full" onClick={onAction}>
        {action}
      </Button>
    </div>
  );
}

function BindBody({
  view,
  pending,
  error,
  onConfirm,
  onDone,
}: {
  view: LarkBindView;
  pending: boolean;
  error?: string;
  onConfirm: () => void;
  onDone: () => void;
}): React.JSX.Element {
  switch (view.kind) {
    case "missing":
      return (
        <Outcome art={<PixelIllustration name="error" cell={3} />} title="This link is incomplete" action="Go to ton618" onAction={onDone}>
          Open the full link the bot sent you.
        </Outcome>
      );
    case "invalid":
      return (
        <Outcome art={<PixelIllustration name="error" cell={3} />} title="This link doesn't work" action="Go to ton618" onAction={onDone}>
          {view.message}
        </Outcome>
      );
    case "used":
    case "expired":
      return (
        <Outcome
          art={<PixelIllustration name="chat" cell={3} />}
          title={view.kind === "used" ? "This link was already used" : "This link has expired"}
          action="Go to ton618"
          onAction={onDone}
        >
          Message {larkBindBotName(view.info)} again for a new one.
        </Outcome>
      );
    case "linked":
      return (
        <Outcome
          art={<SuccessCheck size={52} />}
          title="You're linked"
          action={`Open ${larkBindBotName(view.info)}`}
          onAction={onDone}
          primary
        >
          {view.delivered
            ? `${larkBindBotName(view.info)} is on it. The reply arrives in ${view.info.cloud}.`
            : `Message ${larkBindBotName(view.info)} again in ${view.info.cloud}.`}
        </Outcome>
      );
    case "not_member":
    case "confirm": {
      const { info } = view;
      const member = view.kind === "confirm";
      const bot = larkBindBotName(info);
      const account = info.userEmail || info.userName || "your account";
      return (
        <div className="flex flex-col gap-5">
          <Heading title={member ? `Link your ${info.cloud} account` : "You're not in this workspace"}>
            {member
              ? `So ${bot} knows who's asking. Once only.`
              : `${bot} only answers members of ${info.workspaceName || "its workspace"}. Ask an admin to invite ${account}.`}
          </Heading>

          <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] bg-secondary/45">
            <IdentityRow label={`From ${info.cloud}`}>
              <span className="flex min-w-0 flex-col items-end gap-0.5">
                <span className="font-medium text-foreground">{info.senderWhere ? capitalize(info.senderWhere) : "Message"} to {bot}</span>
                {info.senderId && <span className="font-mono text-[11px] text-muted-foreground-2">{shortSenderId(info.senderId)}</span>}
              </span>
            </IdentityRow>
            {info.message && (
              <div className="px-3.5 py-2.5">
                <p className="line-clamp-2 border-l-2 border-border-3 pl-2.5 text-caption break-words text-foreground">{info.message}</p>
              </div>
            )}
            <IdentityRow label={member ? "Runs as" : "Signed in as"}>
              <span className="truncate font-medium text-foreground">{account}</span>
            </IdentityRow>
          </div>

          {member && (
            <p className="flex items-start gap-2 text-micro leading-relaxed text-muted-foreground-2">
              <Info className="mt-px size-3.5 shrink-0" />
              <span>Only link if you sent this message. If someone forwarded you this link, just close it.</span>
            </p>
          )}

          {error && (
            <p role="alert" className="-mt-2 text-micro text-destructive">
              {error}
            </p>
          )}

          {member ? (
            <div className="flex flex-col gap-1.5">
              <Button type="button" className="w-full" disabled={pending} onClick={onConfirm}>
                {pending ? (
                  <>
                    <DotGridLoader size={12} />
                    <span>Linking…</span>
                  </>
                ) : (
                  <>
                    <Link2 className="size-4" />
                    <span>Link account</span>
                  </>
                )}
              </Button>
              <Button type="button" variant="ghost" size="sm" disabled={pending} onClick={onDone} className="text-muted-foreground-2 hover:text-foreground">
                Not now
              </Button>
            </div>
          ) : (
            <Button type="button" variant="outline" className="w-full" onClick={onDone}>
              Go to ton618
            </Button>
          )}
        </div>
      );
    }
  }
}

function capitalize(s: string): string {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** ou_1234…cdef: enough of a Lark open_id to compare without the whole string. */
function shortSenderId(id: string): string {
  return id.length > 14 ? `${id.slice(0, 7)}…${id.slice(-4)}` : id;
}

function IdentityRow({ label, children }: { label: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-h-11 items-center justify-between gap-3 px-3.5 py-2.5 text-caption">
      <span className="shrink-0 text-muted-foreground-2">{label}</span>
      {children}
    </div>
  );
}
