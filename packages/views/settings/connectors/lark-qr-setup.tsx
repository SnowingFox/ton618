import * as React from "react";
import { QRCode } from "react-qr-code";
import { Check, Copy, ExternalLink, RefreshCw, Smartphone, TriangleAlert } from "lucide-react";
import {
  Ton618ApiError,
  useBeginLarkRegistration,
  useCancelLarkRegistration,
  useLarkRegistration,
  type LarkDomain,
  type LarkRegistrationSession,
} from "@ton618/core";
import { Button, DotGridLoader, DurationRoll, Skeleton, TextShimmer, buttonVariants, cn, copyText } from "@ton618/ui";
import {
  larkQrPhase,
  larkRegionLabel,
  registrationErrorView,
  remainingMs,
  type LarkQrPhase,
} from "./lark-integration-model";

/** Ticks once a second while `active`. */
export function useNow(active: boolean): number {
  const [now, setNow] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [active]);
  return now;
}

export interface LarkQrSetup {
  phase: LarkQrPhase;
  session?: LarkRegistrationSession;
  beginError: Error | null;
  lost: boolean;
  /** Milliseconds left on the code. */
  left: number;
  start: (input: { region: LarkDomain; botId: string }) => void;
  /** Stop (cancelling a pending session on the server) and go back to idle. */
  stop: () => void;
}

/**
 * One QR (device-flow) setup of a Feishu/Lark bot for a captain: begin, poll every second, and
 * report a single phase (see larkQrPhase). Leaving (unmount) cancels a pending session. Shared
 * by the connect dialog and the captain's Lark pane so both behave the same.
 */
export function useLarkQrSetup(): LarkQrSetup {
  const begin = useBeginLarkRegistration();
  const cancel = useCancelLarkRegistration();
  const [started, setStarted] = React.useState(false);
  const [sessionId, setSessionId] = React.useState<string>();
  const query = useLarkRegistration(sessionId);
  const session = sessionId ? query.data : undefined;
  const lost = query.error instanceof Ton618ApiError && query.error.status === 404;
  const now = useNow(started && session?.status === "pending");
  const phase = larkQrPhase({ started, beginError: begin.error, session, lost, now });

  const pendingRef = React.useRef<string | undefined>(undefined);
  pendingRef.current = session?.status === "pending" ? session.sessionId : undefined;
  const cancelMutate = cancel.mutate;
  React.useEffect(
    () => () => {
      if (pendingRef.current) cancelMutate(pendingRef.current);
    },
    [cancelMutate],
  );

  const beginMutate = begin.mutate;
  const beginReset = begin.reset;
  const start = React.useCallback(
    (input: { region: LarkDomain; botId: string }) => {
      if (pendingRef.current) cancelMutate(pendingRef.current);
      pendingRef.current = undefined;
      setSessionId(undefined);
      beginReset();
      setStarted(true);
      beginMutate(input, { onSuccess: (s) => setSessionId(s.sessionId), onError: () => undefined });
    },
    [beginMutate, beginReset, cancelMutate],
  );
  const stop = React.useCallback(() => {
    if (pendingRef.current) cancelMutate(pendingRef.current);
    pendingRef.current = undefined;
    setSessionId(undefined);
    beginReset();
    setStarted(false);
  }, [beginReset, cancelMutate]);

  return { phase, session, beginError: begin.error, lost, left: remainingMs(session?.expiresAt, now), start, stop };
}

const QR_SIZE = 184;

/**
 * The scan view of a QR setup: the code while waiting, then the outcome (expired, cancelled in
 * Feishu, or an error, each with a way to start again). Fixed footprint in every phase.
 */
export function LarkQrScan({
  region,
  setup,
  onRetry,
  className,
}: {
  region: LarkDomain;
  setup: LarkQrSetup;
  onRetry: () => void;
  className?: string;
}): React.JSX.Element {
  const cloud = larkRegionLabel(region);
  const { phase, session, beginError, lost, left } = setup;
  const failed = phase === "expired" || phase === "denied" || phase === "error";
  const errorView = !failed
    ? undefined
    : beginError
      ? { title: `Could not reach ${cloud}`, detail: beginError.message, retryLabel: "Retry" }
      : phase === "expired"
        ? registrationErrorView({ region, reason: "expired" })
        : registrationErrorView(session, lost);
  const showQr = Boolean(session?.qrUrl) && phase === "waiting";

  return (
    <div data-slot="lark-qr-scan" data-phase={phase} className={cn("flex flex-col items-center gap-3", className)}>
      <div
        className="relative grid place-items-center rounded-xl border-[0.5px] border-card-hairline bg-white p-3 shadow-card"
        style={{ width: QR_SIZE + 24, height: QR_SIZE + 24 }}
      >
        {showQr && session ? (
          <QRCode value={session.qrUrl} size={QR_SIZE} level="M" bgColor="#ffffff" fgColor="#0a0a0a" title={`Scan with ${cloud}`} />
        ) : failed ? (
          <div className="flex flex-col items-center gap-2 px-4 text-center text-neutral-700">
            <TriangleAlert className="size-5" />
            <span className="text-caption font-medium">{errorView?.title}</span>
          </div>
        ) : phase === "success" ? (
          <div className="flex flex-col items-center gap-2 px-4 text-center text-neutral-800">
            <span className="grid size-9 place-items-center rounded-full bg-neutral-900 text-white">
              <Check className="size-4" />
            </span>
            <span className="text-caption font-medium">Connected</span>
          </div>
        ) : (
          <Skeleton className="size-full rounded-md" />
        )}
      </div>

      {failed && errorView ? (
        <div className="flex min-h-[52px] w-full flex-col items-center gap-2 text-center">
          {errorView.detail && (
            <p className="line-clamp-2 max-w-[360px] break-words text-caption text-muted-foreground-2">{errorView.detail}</p>
          )}
          <Button type="button" size="sm" variant="outline" onClick={onRetry}>
            <RefreshCw className="size-3.5" />
            {errorView.retryLabel}
          </Button>
        </div>
      ) : phase === "success" ? (
        <div className="flex min-h-[52px] w-full flex-col items-center justify-center gap-1 text-center">
          <p className="text-caption font-medium text-foreground">Connected: {session?.botName || "your bot"}</p>
          <p className="text-micro text-muted-foreground-2">Messages to this bot now reach your captain.</p>
        </div>
      ) : (
        <div className="flex min-h-[52px] w-full flex-col items-center gap-1.5 text-center">
          <p className="flex items-center gap-1.5 text-caption text-muted-foreground-1">
            <Smartphone className="size-3.5 shrink-0" />
            Open {cloud} on your phone and scan to create your bot.
          </p>
          <div className="flex items-center gap-2 text-caption">
            <DotGridLoader size={11} label="Waiting for authorization" className="text-muted-foreground-2" />
            <TextShimmer tone="tertiary">Waiting for you to authorize in {cloud}…</TextShimmer>
            <span className="text-muted-foreground-3">·</span>
            <span className="text-muted-foreground-2">
              {session ? (
                <>
                  <DurationRoll ms={Math.max(left, 1000)} align="end" /> left
                </>
              ) : (
                <Skeleton className="inline-block h-3 w-14 align-middle" />
              )}
            </span>
          </div>
        </div>
      )}

      <div className="flex w-full items-center justify-center gap-2 border-t-[0.5px] border-border-1 pt-3">
        {showQr && session ? (
          <>
            <a href={session.qrUrl} target="_blank" rel="noreferrer" className={buttonVariants({ variant: "outline", size: "xs" })}>
              <ExternalLink className="size-3" />
              Open in {cloud}
            </a>
            <CopyButton text={session.qrUrl} label="Copy link" />
          </>
        ) : phase === "starting" ? (
          <>
            <Skeleton className="h-[var(--button-height-xs)] w-28" />
            <Skeleton className="h-[var(--button-height-xs)] w-20" />
          </>
        ) : (
          <span className="h-[var(--button-height-xs)]" />
        )}
      </div>
    </div>
  );
}

export function CopyButton({
  text,
  label,
  copiedLabel = "Copied",
  variant = "ghost",
}: {
  text: string;
  label: string;
  copiedLabel?: string;
  variant?: "ghost" | "outline";
}): React.JSX.Element {
  const [copied, setCopied] = React.useState(false);
  React.useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(t);
  }, [copied]);
  return (
    <Button
      type="button"
      size="xs"
      variant={variant}
      onClick={() => {
        void copyText(text).then((ok) => ok && setCopied(true));
      }}
    >
      {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
      <span className="inline-block min-w-[7ch] text-left">{copied ? copiedLabel : label}</span>
    </Button>
  );
}
