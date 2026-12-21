import * as React from "react";
import { ExternalLink, Info, Link2 } from "lucide-react";
import { useLocation, useNavigate } from "react-router-dom";
import {
  usePlatform,
  useConfirmLarkBindVerify,
  useLarkBind,
  useLarkBindVerifyPoll,
  useStartLarkBindVerify,
  type LarkBindVerify,
} from "@ton618/core";
import { Button, DotGridLoader, LarkLogo, PixelIllustration, Skeleton, TextShimmer, Ton618Mark, cn } from "@ton618/ui";
import { SuccessCheck } from "./connectors/lark-qr-setup";
import { captainRoutePath } from "../navigation";
import { BARE_PANEL_CLASS, BareRouteBackdrop } from "../onboarding/bare-route-chrome";
import { larkBindBotName, larkBindRetryText, larkBindView, type LarkBindView } from "./lark-bind-model";

/**
 * /lark/bind?token=…: a Feishu/Lark user who messaged a bot before linking their account lands
 * here (after signing in to ton618). The link alone proves nothing about who opened it, so the
 * page asks them to confirm with Feishu/Lark for the bot's own app; the server goes on only when
 * Feishu names the person the link was sent to (TON-131), and the member then confirms linking
 * that Feishu account to their own ton618 account. Once linked, the message that triggered the
 * link is delivered to the bot.
 *
 * One centered card per state, one primary action. The page never shows the held message, the
 * sender or the workspace before the link is theirs (TON-132).
 */
export function LarkBindPage(): React.JSX.Element {
  const location = useLocation();
  const navigate = useNavigate();
  const platform = usePlatform();
  const token = React.useMemo(
    () => new URLSearchParams(location.search).get("token")?.trim() || undefined,
    [location.search],
  );
  const bind = useLarkBind(token);
  const start = useStartLarkBindVerify(token ?? "");
  const confirm = useConfirmLarkBindVerify(token ?? "");
  const [check, setCheck] = React.useState<LarkBindVerify>();
  const open = check ?? bind.data?.verify;
  const poll = useLarkBindVerifyPoll(token ?? "", open);
  const polled = poll.data && poll.data.id === open?.id ? poll.data : open;
  const latest = confirm.data && confirm.data.id === polled?.id ? confirm.data : polled;
  const view = larkBindView({ token, info: bind.data, error: bind.error, verify: latest });

  const begin = () => {
    // Open the tab inside the click so the browser allows it, then point it at Feishu.
    const tab = typeof window !== "undefined" && !platform.isDesktop ? window.open("", "_blank") : null;
    start.mutate(undefined, {
      onSuccess: (v) => {
        setCheck(v);
        if (v.status === "pending" && v.verifyUrl) {
          if (tab) {
            tab.opener = null; // Feishu's page gets no handle on this one
            tab.location.href = v.verifyUrl;
          } else void platform.openExternal(v.verifyUrl);
        } else {
          tab?.close();
        }
      },
      onError: () => tab?.close(),
    });
  };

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
            starting={start.isPending}
            confirming={confirm.isPending}
            error={start.error?.message ?? confirm.error?.message}
            onStart={begin}
            onConfirm={(id) => confirm.mutate(id)}
            onOpen={(url) => void platform.openExternal(url)}
            onDone={() => navigate(view.kind === "linked" && view.botId ? captainRoutePath(view.botId) : "/new", { replace: true })}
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
  starting,
  confirming,
  error,
  onStart,
  onConfirm,
  onOpen,
  onDone,
}: {
  view: LarkBindView;
  starting: boolean;
  confirming: boolean;
  error?: string;
  onStart: () => void;
  onConfirm: (id: string) => void;
  onOpen: (url: string) => void;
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
          Message the bot again for a new one.
        </Outcome>
      );
    case "not_member":
      return (
        <Outcome art={<PixelIllustration name="chat" cell={3} />} title="You're not in this workspace" action="Go to ton618" onAction={onDone}>
          Ask an admin to invite you, then open the link again.
        </Outcome>
      );
    case "linked":
      return (
        <Outcome
          art={<SuccessCheck size={52} />}
          title="You're linked"
          action={view.botId ? `Open ${larkBindBotName(view)}` : "Go to ton618"}
          onAction={onDone}
          primary
        >
          {view.delivered
            ? `${larkBindBotName(view)} is on it. The reply arrives in ${view.cloud}.`
            : `Message ${larkBindBotName(view)} again in ${view.cloud}.`}
        </Outcome>
      );
    case "check":
      return (
        <div className="flex flex-col gap-5">
          <Heading title={`Link your ${view.cloud} account`}>
            {view.retry ? larkBindRetryText(view.retry, view.cloud) : `Confirm with ${view.cloud} that you're the one who messaged the bot. Once only.`}
          </Heading>
          {error && (
            <p role="alert" className="-mt-2 text-center text-micro text-muted-foreground-1">
              {error}
            </p>
          )}
          <div className="flex flex-col gap-1.5">
            <Button variant="outline" type="button" className="w-full" disabled={starting} onClick={onStart}>
              {starting ? (
                <>
                  <DotGridLoader size={12} />
                  <span>Opening {view.cloud}…</span>
                </>
              ) : (
                <>
                  <LarkLogo size={14} />
                  <span>{view.retry ? "Try again" : `Continue with ${view.cloud}`}</span>
                </>
              )}
            </Button>
            <Button type="button" variant="ghost" size="sm" disabled={starting} onClick={onDone} className="text-muted-foreground-2 hover:text-foreground">
              Not now
            </Button>
          </div>
          <p className="flex items-start gap-2 text-micro leading-relaxed text-muted-foreground-2">
            <Info className="mt-px size-3.5 shrink-0" />
            <span>The link works only for the person it was sent to. A forwarded link won't link anyone.</span>
          </p>
        </div>
      );
    case "waiting": {
      const { verify } = view;
      return (
        <div className="flex flex-col gap-5">
          <Heading title={`Approve in ${view.cloud}`}>
            <TextShimmer tone="tertiary">{`Waiting for ${view.cloud}`}</TextShimmer>
          </Heading>
          {verify.userCode && (
            <div className="flex flex-col items-center gap-1 rounded-[var(--radius-card)] bg-secondary/45 px-3.5 py-3">
              <span className="text-micro text-muted-foreground-2">Code shown in {view.cloud}</span>
              <span className="font-mono text-title-sm tracking-[0.12em] text-foreground tabular-nums">{verify.userCode}</span>
            </div>
          )}
          <Button type="button" variant="outline" className="w-full" onClick={() => verify.verifyUrl && onOpen(verify.verifyUrl)}>
            <ExternalLink className="size-3.5" />
            <span>Open {view.cloud} again</span>
          </Button>
          <p className="flex items-start gap-2 text-micro leading-relaxed text-muted-foreground-2">
            <Info className="mt-px size-3.5 shrink-0" />
            <span>Approve only on your own device. Never share this code or page.</span>
          </p>
        </div>
      );
    }
    case "confirm": {
      const { verify } = view;
      return (
        <div className="flex flex-col gap-5">
          <Heading title="Link this account?">{`${view.cloud} confirmed it's you. Messages from it will run as your ton618 account.`}</Heading>
          <div className="flex flex-col divide-y-[0.5px] divide-border-1 overflow-hidden rounded-[var(--radius-card)] bg-secondary/45">
            <IdentityRow label={view.cloud}>
              <span className="truncate font-medium text-foreground">{verify.larkName || `Your ${view.cloud} account`}</span>
            </IdentityRow>
            <IdentityRow label="Runs as">
              <span className="truncate font-medium text-foreground">{verify.account || "Your ton618 account"}</span>
            </IdentityRow>
          </div>
          {error && (
            <p role="alert" className="-mt-2 text-center text-micro text-muted-foreground-1">
              {error}
            </p>
          )}
          <div className="flex flex-col gap-1.5">
            <Button variant="plate" type="button" className="w-full" disabled={confirming} onClick={() => onConfirm(verify.id)}>
              {confirming ? (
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
            <Button type="button" variant="ghost" size="sm" disabled={confirming} onClick={onDone} className="text-muted-foreground-2 hover:text-foreground">
              Not now
            </Button>
          </div>
          <p className="flex items-start gap-2 text-micro leading-relaxed text-muted-foreground-2">
            <Info className="mt-px size-3.5 shrink-0" />
            <span>Not your {view.cloud} name? Someone else approved. Close this page.</span>
          </p>
        </div>
      );
    }
  }
}

function IdentityRow({ label, children }: { label: string; children: React.ReactNode }): React.JSX.Element {
  return (
    <div className="flex min-h-11 items-center justify-between gap-3 px-3.5 py-2.5 text-caption">
      <span className="shrink-0 text-muted-foreground-2">{label}</span>
      {children}
    </div>
  );
}
