import * as React from "react";
import { AlertTriangle, Check, Link2, MessageCircle, ShieldCheck } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import { useConfirmLarkBind, useLarkBind } from "@ton618/core";
import {
  Button,
  DotGridLoader,
  IconTile,
  LarkLogo,
  Pill,
  Skeleton,
  Ton618Wordmark,
  cn,
} from "@ton618/ui";
import { BARE_PANEL_CLASS, BareRouteBackdrop } from "../onboarding/bare-route-chrome";
import { larkBindBotName, larkBindView, type LarkBindView } from "./lark-bind-model";

/**
 * /lark/bind?token=…: a Feishu/Lark user who messaged a bot before linking their account lands
 * here (after signing in) to confirm which ton618 account their chat identity belongs to. Once
 * confirmed, the message that triggered the link is delivered to the bot.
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
  const cloud = bind.data?.cloud || "Feishu";

  return (
    <div className="relative flex min-h-dvh w-full flex-col items-center justify-center overflow-hidden bg-bg px-3 py-10 text-foreground sm:px-4">
      <BareRouteBackdrop />
      <div className={cn(BARE_PANEL_CLASS, "relative z-10 max-w-[460px] gap-5 p-5 sm:p-6")}>
        <div className="flex items-center justify-between">
          <Ton618Wordmark markSize={18} className="text-label" />
          <Pill tone="outline">
            <LarkLogo size={12} />
            <span>Link {cloud} account</span>
          </Pill>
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
    </div>
  );
}

function BindSkeleton(): React.JSX.Element {
  return (
    <div className="flex flex-col gap-5" aria-hidden="true">
      <div className="flex flex-col gap-2">
        <Skeleton className="h-7 w-56 rounded-[4px]" />
        <Skeleton className="h-4 w-full rounded-[3px]" />
      </div>
      <Skeleton className="h-[122px] w-full rounded-[var(--radius-card)]" />
      <div className="flex justify-end gap-1.5">
        <Skeleton className="h-[var(--button-height-default)] w-20" />
        <Skeleton className="h-[var(--button-height-default)] w-36" />
      </div>
    </div>
  );
}

function Notice({ tone, title, children }: { tone: "ok" | "warn"; title: string; children?: React.ReactNode }): React.JSX.Element {
  return tone === "ok" ? (
    <div className="flex items-start gap-3 rounded-[var(--radius-card)] bg-section p-4">
      <IconTile>
        <Check />
      </IconTile>
      <div className="flex min-w-0 flex-col gap-1">
        <p className="text-label font-medium text-foreground">{title}</p>
        {children && <div className="text-caption text-muted-foreground-2">{children}</div>}
      </div>
    </div>
  ) : (
    <div className="flex items-start gap-2.5 rounded-[var(--radius-card)] bg-destructive-soft/60 px-3.5 py-3 text-caption text-destructive">
      <AlertTriangle className="mt-0.5 size-4 shrink-0" />
      <div className="flex flex-col gap-0.5">
        <span className="font-medium">{title}</span>
        {children && <span>{children}</span>}
      </div>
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
        <div className="flex flex-col gap-4">
          <Notice tone="warn" title="This link is incomplete">
            Open the full link the bot sent you, or send the bot a new message for a fresh one.
          </Notice>
          <Button type="button" variant="outline" className="w-full" onClick={onDone}>
            Go to ton618
          </Button>
        </div>
      );
    case "invalid":
      return (
        <div className="flex flex-col gap-4">
          <Notice tone="warn" title="This link doesn't work">
            {view.message}
          </Notice>
          <Button type="button" variant="outline" className="w-full" onClick={onDone}>
            Go to ton618
          </Button>
        </div>
      );
    case "used":
    case "expired":
      return (
        <div className="flex flex-col gap-4">
          <Notice tone="warn" title={view.kind === "used" ? "This link was already used" : "This link has expired"}>
            Links work once and expire after 30 minutes. Send {larkBindBotName(view.info)} a new message in {view.info.cloud} to get a fresh one.
          </Notice>
          <Button type="button" variant="outline" className="w-full" onClick={onDone}>
            Go to ton618
          </Button>
        </div>
      );
    case "linked":
      return (
        <div className="flex flex-col gap-4">
          <Notice tone="ok" title={`Your ${view.info.cloud} account is linked`}>
            {view.delivered
              ? `${larkBindBotName(view.info)} is working on your message. Head back to ${view.info.cloud}; the reply arrives in the same chat.`
              : `Go back to ${view.info.cloud} and message ${larkBindBotName(view.info)} again.`}
          </Notice>
          <Button type="button" variant="outline" className="w-full" onClick={onDone}>
            <MessageCircle className="size-4" />
            <span>Open {larkBindBotName(view.info)} in ton618</span>
          </Button>
        </div>
      );
    case "not_member":
    case "confirm": {
      const { info } = view;
      const member = view.kind === "confirm";
      return (
        <div className="flex flex-col gap-5">
          <div className="flex flex-col gap-1">
            <h1 className="text-title-lg font-semibold tracking-[-0.025em] text-foreground">
              Link your {info.cloud} account
            </h1>
            <p className="text-caption text-muted-foreground-2">
              {larkBindBotName(info)} needs to know who you are in ton618 before it takes requests from {info.cloud}. You only do
              this once.
            </p>
          </div>

          <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] border-[0.5px] border-border-2">
            <Row label="Bot">{larkBindBotName(info)}</Row>
            <Row label="Workspace">{info.workspaceName || "—"}</Row>
            <Row label="Your ton618 account">{info.userEmail || info.userName || "Signed-in user"}</Row>
            {info.senderId && (
              <Row label={`${info.cloud} sender`}>
                <span className="font-mono text-[11px]">{shortSenderId(info.senderId)}</span>
                {info.senderWhere ? <span className="text-muted-foreground-2"> · {info.senderWhere}</span> : null}
              </Row>
            )}
            {info.message && (
              <div className="flex flex-col gap-1 px-3.5 py-2.5 text-caption">
                <span className="text-muted-foreground-2">Your message</span>
                <span className="line-clamp-3 break-words text-foreground">{info.message}</span>
              </div>
            )}
          </div>

          {member ? (
            <div className="flex items-start gap-2 text-caption text-muted-foreground-2">
              <ShieldCheck className="mt-px size-3.5 shrink-0" />
              <span>
                Confirm only if you just messaged {larkBindBotName(info)} in {info.cloud} yourself. If someone sent you this link,
                don&apos;t confirm it: their messages would run as your account.
              </span>
            </div>
          ) : (
            <Notice tone="warn" title={`You're not a member of ${info.workspaceName || "this workspace"}`}>
              Only workspace members can use this bot. Ask a workspace admin to invite {info.userEmail || "you"}, then open the link again
              (or sign in with a different account).
            </Notice>
          )}

          {error && (
            <p role="alert" className="text-micro text-destructive">
              {error}
            </p>
          )}

          <div className="-mx-5 -mb-5 flex items-center justify-end gap-1.5 border-t-[0.5px] border-border-1 px-5 py-3.5 sm:-mx-6 sm:-mb-6 sm:px-6">
            <Button type="button" variant="ghost" disabled={pending} onClick={onDone} className="text-muted-foreground-1 hover:text-foreground">
              Cancel
            </Button>
            <Button type="button" disabled={!member || pending} onClick={onConfirm}>
              {pending ? (
                <>
                  <DotGridLoader size={12} label="Linking" />
                  <span>Linking…</span>
                </>
              ) : (
                <>
                  <Link2 className="size-4" />
                  <span>Link account</span>
                </>
              )}
            </Button>
          </div>
        </div>
      );
    }
  }
}

/** ou_1234…cdef: enough of a Lark open_id to compare without the whole string. */
function shortSenderId(id: string): string {
  return id.length > 14 ? `${id.slice(0, 7)}…${id.slice(-4)}` : id;
}

function Row({ label, children }: { label: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-h-10 items-center justify-between gap-3 px-3.5 py-2.5 text-caption">
      <span className="text-muted-foreground-2">{label}</span>
      <span className="truncate font-medium text-foreground">{children}</span>
    </div>
  );
}
